// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func TestScheduledMessagesOfflineByTopic(t *testing.T) {
	ctx := context.Background()
	s := New(nil)
	defer s.Close()
	if err := s.Configure(ctx, "a", filepath.Join(t.TempDir(), "history"), nil); err != nil {
		t.Fatal(err)
	}
	first := model.ScheduledMessage{ID: 1, Schedule: model.Schedule{At: time.Unix(1_900_000_000, 0)}, Message: model.Message{Key: model.MessageKey{AccountID: "a", ChatID: 5}}}
	second := first
	second.ID = 2
	second.Message.ForumTopic = true
	second.Message.ReplyToTopID = 7
	if err := s.Cache().ReplaceScheduledMessages(ctx, 5, []model.ScheduledMessage{second, first}); err != nil {
		t.Fatal(err)
	}
	for _, topic := range []struct {
		root int
		want model.ScheduledID
	}{{model.GeneralTopic, 1}, {7, 2}} {
		s.history.mu.Lock()
		view := s.history.topicChat(5, model.Topic{ID: topic.root})
		s.history.mu.Unlock()
		queue, err := s.ScheduledMessages(ctx, view.ID)
		if err != nil || len(queue) != 1 || queue[0].ID != topic.want || queue[0].Message.Key.ChatID != 5 {
			t.Fatalf("topic %d: %+v, %v", topic.root, queue, err)
		}
	}
	if got, err := s.ScheduledMessages(ctx, 5); err != nil || len(got) != 2 || got[0].ID != 1 {
		t.Fatalf("peer queue: %+v, %v", got, err)
	}
}

func TestScheduledSendSeparateFromGhost(t *testing.T) {
	ctx := context.Background()
	l := &laterServer{}
	s := laterStore(t, filepath.Join(t.TempDir(), "history"), l)
	when := model.Schedule{At: s.serverNow().Add(24 * time.Hour)}
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 1, Text: "tomorrow", Schedule: when}); err != nil {
		t.Fatal(err)
	}
	if err := s.queueForward(ctx, 5, []model.MessageID{2, 3}, 5, true, model.ForwardOptions{Schedule: model.Schedule{WhenOnline: true}, Silent: true}); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.Cache().Outgoing(ctx); err != nil || len(rows) != 0 {
		t.Fatal("outbox still waiting for delivery", err)
	}
	if h := s.History(5); len(h.Messages) != 9 {
		t.Fatal("schedule leaked into history")
	}
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 2, Text: "ghost"}); err != nil {
		t.Fatal(err)
	}
	queue, err := s.ScheduledMessages(ctx, 5)
	if err != nil || len(queue) != 3 || queue[0].ID != 1 || queue[0].Schedule.At.Unix() != when.At.Unix() || !queue[1].Schedule.WhenOnline || !queue[2].Schedule.WhenOnline {
		t.Fatalf("wrong queue: %+v, %v", queue, err)
	}
	l.mu.Lock()
	dates := slices.Clone(l.dates)
	silent := l.forwardSilent
	l.mu.Unlock()
	if !silent {
		t.Fatal("scheduled forward lost its silent flag")
	}
	if len(dates) != 3 || dates[0] != int(when.At.Unix()) || dates[1] != scheduledWhenOnline || dates[2] >= dates[0] {
		t.Fatalf("dates %v", dates)
	}
	wantTexts(t, "on their way", onTheirWay(s), "ghost")
}

func scheduledRow(id, date int, text string) *tg.Message {
	return &tg.Message{PeerID: &tg.PeerUser{UserID: 5}, Out: true, ID: id, Date: date, Message: text}
}

func requireSchedule(t *testing.T, s *Store, texts ...string) []model.ScheduledMessage {
	t.Helper()
	queue, err := s.ScheduledMessages(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range queue {
		if m.Message.Key.MessageID != 0 || m.Message.Key.ChatID != 5 {
			t.Fatalf("history key in queue: %+v", m)
		}
		got = append(got, m.Message.Text)
	}
	wantTexts(t, "schedule", got, texts...)
	return queue
}

// A full reply races an edit and a deletion from another device. It
// still contributes the unchanged entries. A lookup can only remove
// the IDs requested, and a failed refresh leaves the snapshot alone.
func TestScheduledRefresh(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	date := int(time.Now().Add(time.Hour).Unix())
	calls := 0
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.MessagesGetScheduledHistoryRequest:
			calls++
			switch calls {
			case 1:
				if r.Hash != 0 {
					t.Fatal("nonzero initial hash")
				}
				if err := s.Handle(ctx, &tg.UpdatesCombined{Updates: []tg.UpdateClass{
					&tg.UpdateNewScheduledMessage{Message: scheduledRow(1, date, "edited")},
					&tg.UpdateDeleteScheduledMessages{Peer: &tg.PeerUser{UserID: 5}, Messages: []int{2}},
				}}); err != nil {
					t.Fatal(err)
				}
				video := scheduledRow(4, date, "processing")
				video.VideoProcessingPending = true
				return &tg.MessagesMessages{Messages: []tg.MessageClass{scheduledRow(1, date, "stale"), scheduledRow(2, date, "gone"), scheduledRow(3, scheduledWhenOnline, "online"), video}}, nil
			case 2:
				if r.Hash == 0 {
					t.Fatal("missing queue hash")
				}
				return &tg.MessagesMessagesNotModified{}, nil
			case 3:
				return nil, errors.New("offline")
			default:
				return &tg.MessagesMessages{}, nil
			}
		case *tg.MessagesGetScheduledMessagesRequest:
			if !slices.Equal(r.ID, []int{1, 7}) {
				t.Fatal(r.ID)
			}
			return &tg.MessagesMessages{Messages: []tg.MessageClass{&tg.MessageEmpty{ID: 1}, scheduledRow(7, date, "lookup")}}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	for range 2 {
		if err := s.RefreshScheduledMessages(ctx, 5); err != nil {
			t.Fatal(err)
		}
		requireSchedule(t, s, "edited", "online")
	}
	if err := s.RefreshScheduledMessages(ctx, 5, 1, 7); err != nil {
		t.Fatal(err)
	}
	requireSchedule(t, s, "lookup", "online")
	if err := s.RefreshScheduledMessages(ctx, 5); err == nil {
		t.Fatal("lost refresh error")
	}
	requireSchedule(t, s, "lookup", "online")
	if err := s.RefreshScheduledMessages(ctx, 5); err != nil {
		t.Fatal(err)
	}
	requireSchedule(t, s)
}

// The same ID is already in history. Editing a caption or moving its
// time must never edit that message. The server alone assigns a new
// history ID on delivery and may replay both updates.
func TestScheduledActions(t *testing.T) {
	ctx := context.Background()
	s := laterStore(t, filepath.Join(t.TempDir(), "history"), &laterServer{})
	when := int(time.Now().Add(time.Hour).Unix())
	peer := &tg.PeerUser{UserID: 5}
	m := scheduledRow(1, when, "before")
	m.SetScheduleRepeatPeriod(86400)
	if err := s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewScheduledMessage{Message: m}, &tg.UpdateNewScheduledMessage{Message: scheduledRow(2, when, "discard")}}}); err != nil {
		t.Fatal(err)
	}
	var delivered *tg.Updates
	refuse := true
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.MessagesEditMessageRequest:
			date, ok := r.GetScheduleDate()
			if r.ID != 1 || !ok {
				t.Fatal("editing history instead of schedule")
			}
			text, changed := r.GetMessage()
			if changed {
				if date != when || r.ScheduleRepeatPeriod != 86400 || len(r.Entities) != 1 {
					t.Fatal("text edit lost schedule or entities")
				}
			} else {
				if date != when+3600 {
					t.Fatal("wrong new time")
				}
				text = "edited"
			}
			msg := scheduledRow(1, date, text)
			msg.SetScheduleRepeatPeriod(r.ScheduleRepeatPeriod)
			return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewScheduledMessage{Message: msg}}}, nil
		case *tg.MessagesDeleteScheduledMessagesRequest:
			if !slices.Equal(r.ID, []int{2}) {
				t.Fatal(r.ID)
			}
			if refuse {
				return nil, errors.New("refused")
			}
			return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateDeleteScheduledMessages{Peer: peer, Messages: r.ID}}}, nil
		case *tg.MessagesSendScheduledMessagesRequest:
			if !slices.Equal(r.ID, []int{1}) {
				t.Fatal(r.ID)
			}
			gone := &tg.UpdateDeleteScheduledMessages{Peer: peer, Messages: r.ID}
			gone.SetSentMessages([]int{61})
			delivered = &tg.Updates{Updates: []tg.UpdateClass{gone, sentUpdate(61, "edited")}}
			return delivered, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	text := "edited"
	if err := s.EditScheduledMessage(ctx, 5, 1, model.ScheduledEdit{Text: &text, Entities: []model.Entity{{Kind: "bold", Length: 6}}}); err != nil {
		t.Fatal(err)
	}
	requireSchedule(t, s, "edited", "discard")
	if err := s.EditScheduledMessage(ctx, 5, 1, model.ScheduledEdit{Schedule: model.Schedule{At: time.Unix(int64(when+3600), 0)}}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteScheduledMessages(ctx, 5, []model.ScheduledID{2}); err == nil {
		t.Fatal("lost refusal")
	}
	requireSchedule(t, s, "discard", "edited")
	refuse = false
	if err := s.DeleteScheduledMessages(ctx, 5, []model.ScheduledID{2}); err != nil {
		t.Fatal(err)
	}
	requireSchedule(t, s, "edited")
	if err := s.SendScheduledMessages(ctx, 5, []model.ScheduledID{1, 2}); err == nil {
		t.Fatal("sent partial selection")
	}
	if err := s.SendScheduledMessages(ctx, 5, []model.ScheduledID{1}); err != nil {
		t.Fatal(err)
	}
	if err := s.Handle(ctx, delivered); err != nil {
		t.Fatal(err)
	}
	requireSchedule(t, s)
	h := s.History(5)
	if len(h.Messages) != 10 || h.Messages[0].Text != "old" || h.Messages[9].Key.MessageID != 61 || h.Messages[9].Text != "edited" {
		t.Fatal("wrong history after scheduled send")
	}
}

func TestScheduledSendWire(t *testing.T) {
	ctx := context.Background()
	s := laterStore(t, filepath.Join(t.TempDir(), "history"), &laterServer{})
	at := time.Now().Add(time.Hour)
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		r, ok := in.(*tg.MessagesSendMessageRequest)
		if !ok {
			return nil, fmt.Errorf("unexpected %T", in)
		}
		switch r.Message {
		case "repeat":
			if !r.Silent || int64(r.ScheduleDate) != at.Unix() || r.ScheduleRepeatPeriod != 86400 {
				return nil, errors.New("wrong repeat")
			}
			m := scheduledRow(1, r.ScheduleDate, r.Message)
			m.SetScheduleRepeatPeriod(r.ScheduleRepeatPeriod)
			return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageID{RandomID: r.RandomID, ID: 1}, &tg.UpdateNewScheduledMessage{Message: m}}}, nil
		case "online":
			if r.ScheduleDate != scheduledWhenOnline {
				return nil, errors.New("wrong online date")
			}
			return &tg.UpdateShortSentMessage{ID: 62, Out: true, Date: int(time.Now().Unix())}, nil
		}
		return nil, errors.New("unexpected send")
	})
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 50, Text: "repeat", Silent: true, Schedule: model.Schedule{At: at, Repeat: 24 * time.Hour}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 51, Text: "online", Schedule: model.Schedule{WhenOnline: true}}); err != nil {
		t.Fatal(err)
	}
	if got := requireSchedule(t, s, "repeat"); got[0].Schedule.Repeat != 24*time.Hour {
		t.Fatal("lost repeat")
	}
	if h := s.History(5); len(h.Messages) != 10 || h.Messages[9].Text != "online" {
		t.Fatal("immediate send missing")
	}
	if err := s.QueueMessage(ctx, 5, model.OutgoingMessage{RandomID: 53, Text: "too soon", Schedule: model.Schedule{At: s.serverNow().Add(5 * time.Second)}}); err == nil {
		t.Fatal("accepted a date Telegram would send immediately")
	}
	if err := s.QueueMessage(ctx, 5, model.OutgoingMessage{RandomID: 52, Text: "expired", Schedule: model.Schedule{At: time.Now().Add(-time.Hour)}}); err == nil {
		t.Fatal("accepted expired date")
	}
}

// Visible chats discover another device's queue. After reconnect, even
// a chat no longer on screen must lose messages delivered while away.
func TestScheduledReconnect(t *testing.T) {
	ctx := context.Background()
	changed := make(chan struct{}, 1)
	s := New(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	defer s.Close()
	if err := s.Configure(ctx, "a", filepath.Join(t.TempDir(), "history"), nil); err != nil {
		t.Fatal(err)
	}
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	attach := func(messages ...tg.MessageClass) {
		s.history.mu.Lock()
		defer s.history.mu.Unlock()
		s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
			if _, ok := in.(*tg.MessagesGetScheduledHistoryRequest); !ok {
				return nil, fmt.Errorf("unexpected %T", in)
			}
			return &tg.MessagesMessages{Messages: messages}, nil
		})
	}
	wait := func(n int) {
		t.Helper()
		timeout := time.After(5 * time.Second)
		for {
			q, err := s.ScheduledMessages(ctx, 5)
			if err != nil {
				t.Fatal(err)
			}
			if len(q) == n {
				return
			}
			select {
			case <-changed:
			case <-timeout:
				t.Fatalf("queue has %d messages, want %d", len(q), n)
			}
		}
	}
	attach(scheduledRow(1, scheduledWhenOnline, "elsewhere"))
	s.WatchChat("viewer", 5)
	wait(1)
	s.WatchChat("viewer", 0)
	s.Disconnect()
	if err := s.RefreshScheduledMessages(ctx, 5); err == nil {
		t.Fatal("refresh worked offline")
	}
	requireSchedule(t, s, "elsewhere")
	attach()
	s.refreshScheduledQueues()
	wait(0)
}

func TestScheduledChannelDelivery(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	peer := &tg.PeerChannel{ChannelID: 8}
	chat := peerID(peer)
	post := &tg.Message{ID: 1, Date: 100, Post: true, PeerID: peer, Message: "post"}
	push := &tg.UpdateShort{Update: &tg.UpdateNewScheduledMessage{Message: post}}
	for range 2 {
		if err := s.Handle(ctx, push); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.ScheduledMessages(ctx, chat); err != nil || len(got) != 1 || got[0].ID != 1 || !got[0].Message.Post {
		t.Fatalf("channel queue: %v, %v", got, err)
	}
	gone := &tg.UpdateDeleteScheduledMessages{Peer: peer, Messages: []int{1}}
	gone.SetSentMessages([]int{42})
	sent := *post
	sent.ID, sent.FromScheduled = 42, true
	if err := s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewChannelMessage{Message: &sent}, gone}}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ScheduledMessages(ctx, chat); err != nil || len(got) != 0 {
		t.Fatal("post still scheduled", err)
	}
	if m, ok, err := s.Cache().Message(ctx, chat, 42); err != nil || !ok || m.Text != "post" {
		t.Fatal("channel post missing", err)
	}
}

func TestScheduledGhostStory(t *testing.T) {
	s := laterStore(t, filepath.Join(t.TempDir(), "history"), &laterServer{})
	if err := s.ShareStory(context.Background(), 5, model.StoryMessage(1), 5); err != nil {
		t.Fatal(err)
	}
	requireSchedule(t, s)
}

// The outbox survives an offline restart. A scheduled upload retains its
// date and file even if the original disappears. It must not hold back the
// next ordinary message until that date.
func TestScheduledOutboxRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(path, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db := filepath.Join(dir, "history")
	at := time.Now().Add(24 * time.Hour)
	s := New(nil)
	if err := s.Configure(ctx, "a", db, nil); err != nil {
		t.Fatal(err)
	}
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	s.history.histories[5] = &model.History{}
	request := model.OutgoingMessage{RandomID: 33, Schedule: model.Schedule{At: at}, Files: &model.OutgoingFiles{Paths: []string{path}, Documents: true}}
	if err := s.QueueMessage(ctx, 5, request); err != nil {
		t.Fatal(err)
	}
	if len(s.History(5).Messages) != 0 {
		t.Fatal("offline request in chat")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	l := &laterServer{}
	s = laterStore(t, db, l)
	s.SetGhost(model.Ghost{})
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 34, Text: "now"}); err != nil {
		t.Fatal(err)
	}
	waitOutgoing(t, s, 0)
	q, err := s.ScheduledMessages(ctx, 5)
	if err != nil || len(q) != 1 || q[0].Schedule.At.Unix() != at.Unix() {
		t.Fatalf("restored queue %v, %v", q, err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !slices.Equal(l.atOnce, []string{"now"}) || !slices.Equal(l.dates, []int{int(at.Unix())}) {
		t.Fatal("wrong delivery order", l.atOnce, l.dates)
	}
}
