// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// A request waiting for the network is in the schedule, and can be taken
// back. One that missed its date goes with another.
func TestScheduledLocalRequest(t *testing.T) {
	ctx := t.Context()
	l := &laterServer{}
	s := laterStore(t, filepath.Join(t.TempDir(), "history"), l)
	api := s.history.api
	s.history.api = nil
	at := time.Now().Add(time.Hour)
	revision := s.ScheduledRevision()
	for i, text := range []string{"cancelled", "late"} {
		if err := s.QueueMessage(ctx, 5, model.OutgoingMessage{RandomID: int64(10 + i), Text: text, Schedule: model.Schedule{At: at}}); err != nil {
			t.Fatal(err)
		}
	}
	if s.ScheduledRevision() == revision {
		t.Fatal("queueing did not update the schedule")
	}
	var id model.ScheduledID
	for _, m := range requireSchedule(t, s, "cancelled", "late") {
		if m.ID >= 0 || !m.Message.Sending || m.Message.SendError != "" {
			t.Fatalf("not on its way: %+v", m)
		}
		if m.Message.Text == "cancelled" {
			s.CancelOutgoing(model.MessageKey{AccountID: "a", ChatID: 5, MessageID: model.MessageID(m.ID)})
		} else {
			id = m.ID
		}
	}
	requireSchedule(t, s, "late")
	s.history.mu.Lock()
	s.history.serverOffset = func() time.Duration { return 2 * time.Hour }
	s.history.api = api
	s.history.mu.Unlock()
	s.startOutgoing()
	deadline := time.Now().Add(10 * time.Second)
	for requireSchedule(t, s, "late")[0].Message.SendError == "" {
		if time.Now().After(deadline) {
			t.Fatal("sent past its date")
		}
		time.Sleep(time.Millisecond)
	}
	if f, ok := s.TakeSendFailure(); !ok || !f.TooSoon {
		t.Fatalf("failure %+v", f)
	}
	if err := s.EditScheduledMessage(ctx, 5, id, model.ScheduledEdit{Schedule: model.Schedule{At: at}}); !errors.Is(err, model.ErrScheduleTooSoon) {
		t.Fatal(err)
	}
	next := at.Add(24 * time.Hour)
	if err := s.EditScheduledMessage(ctx, 5, id, model.ScheduledEdit{Schedule: model.Schedule{At: next}}); err != nil {
		t.Fatal(err)
	}
	waitOutgoing(t, s, 0)
	l.mu.Lock()
	defer l.mu.Unlock()
	if !slices.Equal(l.dates, []int{int(next.Unix())}) {
		t.Fatal(l.dates)
	}
}

// Telegram sends what is due at once in the order it took it.
func TestScheduledRetryKeepsOrder(t *testing.T) {
	ctx := t.Context()
	s := laterStore(t, filepath.Join(t.TempDir(), "history"), &laterServer{})
	s.history.api = nil
	at := time.Now().Add(time.Hour)
	for i, m := range []model.OutgoingMessage{
		{Text: "first", Schedule: model.Schedule{At: at}}, {Text: "second", Schedule: model.Schedule{At: at}},
		{Text: "other date", Schedule: model.Schedule{At: at.Add(time.Hour)}},
	} {
		m.RandomID = int64(20 + i)
		if err := s.QueueMessage(ctx, 5, m); err != nil {
			t.Fatal(err)
		}
	}
	var asked []string
	s.history.mu.Lock()
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		r := in.(*tg.MessagesSendMessageRequest)
		asked = append(asked, r.Message)
		if len(asked) == 1 {
			return nil, tgerr.New(500, "INTERNAL")
		}
		id := len(asked)
		return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageID{RandomID: r.RandomID, ID: id}, &tg.UpdateNewScheduledMessage{Message: scheduledRow(id, r.ScheduleDate, r.Message)}}}, nil
	})
	s.history.mu.Unlock()
	s.startOutgoing()
	waitOutgoing(t, s, 0)
	requireSchedule(t, s, "first", "second", "other date")
}

func TestScheduledLocalEmoji(t *testing.T) {
	ctx := t.Context()
	s := laterStore(t, filepath.Join(t.TempDir(), "history"), &laterServer{})
	s.SetLocalPremium(model.AllLocalPremium)
	const text = "a \U0001F642"
	date := int(time.Now().Add(time.Hour).Unix())
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		up := new(tg.Updates)
		switch r := in.(type) {
		case *tg.MessagesSendMessageRequest:
			if len(r.Entities) != 0 {
				return nil, errors.New("sent local emoji")
			}
			up.Updates = []tg.UpdateClass{&tg.UpdateMessageID{RandomID: r.RandomID, ID: 1}, &tg.UpdateNewScheduledMessage{Message: scheduledRow(1, date, r.Message)}}
		case *tg.MessagesEditMessageRequest:
			if len(r.Entities) != 0 {
				return nil, errors.New("sent local emoji in an edit")
			}
			up.Updates = []tg.UpdateClass{&tg.UpdateNewScheduledMessage{Message: scheduledRow(1, date, r.Message)}}
		}
		return up, nil
	})
	emoji := model.Entity{Kind: model.EntityEmoji, Offset: 2, Length: 2, DocumentID: 77}
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 40, Text: text, Entities: []model.Entity{emoji}, Schedule: model.Schedule{At: time.Unix(int64(date), 0)}}); err != nil {
		t.Fatal(err)
	}
	if q := requireSchedule(t, s, text); !slices.Contains(q[0].Message.Entities, emoji) {
		t.Fatal("schedule lost the emoji")
	}
	edited := text + "!"
	if err := s.EditScheduledMessage(ctx, 5, 1, model.ScheduledEdit{Text: &edited, Entities: []model.Entity{emoji}}); err != nil {
		t.Fatal(err)
	}
	if q := requireSchedule(t, s, edited); !slices.Contains(q[0].Message.Entities, emoji) {
		t.Fatal("edit lost the emoji")
	}
	gone := &tg.UpdateDeleteScheduledMessages{Peer: &tg.PeerUser{UserID: 5}, Messages: []int{1}}
	gone.SetSentMessages([]int{61})
	if err := s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{gone, sentUpdate(61, edited)}}); err != nil {
		t.Fatal(err)
	}
	h := s.History(5)
	if m := h.Messages[len(h.Messages)-1]; m.Key.MessageID != 61 || !slices.Contains(m.Entities, emoji) {
		t.Fatalf("delivery lost the emoji: %+v", m)
	}
}

// The page of comments asks for the schedule before the group is known: it
// must be told to ask again, whether or not the queue itself changed.
func TestScheduledCommentsAskedAgain(t *testing.T) {
	s, _, post := discussionStore(t, 105)
	group := peerID(&tg.PeerChannel{ChannelID: 20})
	kept := model.ScheduledMessage{ID: 1, Schedule: model.Schedule{WhenOnline: true}, Message: model.Message{Key: model.MessageKey{AccountID: s.history.account, ChatID: group}, Text: "comment", ReplyToMessageID: 100}}
	if err := s.Cache().ReplaceScheduledMessages(t.Context(), group, []model.ScheduledMessage{kept}); err != nil {
		t.Fatal(err)
	}
	before := s.ScheduledRevision()
	id := s.OpenComments(post).ID
	waitThread(t, s, id, func(h model.History) bool { return h.Counted })
	if s.ScheduledRevision() == before {
		t.Fatal("the group came unnoticed")
	}
	if q, err := s.ScheduledMessages(t.Context(), id); err != nil || len(q) != 1 {
		t.Fatal(q, err)
	}
}

// Telegram gives a reminder as an outgoing message, unlike what Saved Messages
// have: on its way it is on that side already.
func TestScheduledReminderKeepsSide(t *testing.T) {
	s := laterStore(t, filepath.Join(t.TempDir(), "history"), &laterServer{})
	s.history.api = nil
	s.me = model.Profile{ID: 1, FirstName: "Me"}
	if err := s.QueueMessage(t.Context(), 1, model.OutgoingMessage{RandomID: 60, Text: "reminder", Schedule: model.Schedule{At: time.Now().Add(time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	q, err := s.ScheduledMessages(t.Context(), 1)
	if err != nil || len(q) != 1 || !q[0].Message.Sending || !q[0].Message.Outgoing || q[0].Message.SenderID != 1 {
		t.Fatalf("on its way: %+v, %v", q, err)
	}
	row := scheduledRow(1, int(time.Now().Add(time.Hour).Unix()), "reminder")
	row.PeerID, row.FromID = &tg.PeerUser{UserID: 1}, &tg.PeerUser{UserID: 1}
	if err := s.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdateNewScheduledMessage{Message: row}}); err != nil {
		t.Fatal(err)
	}
	q, err = s.ScheduledMessages(t.Context(), 1)
	if err != nil || len(q) != 2 || q[0].Message.Outgoing != q[1].Message.Outgoing || q[0].Message.SenderID != q[1].Message.SenderID || q[0].Message.SenderName != q[1].Message.SenderName {
		t.Fatalf("taken by Telegram: %+v, %v", q, err)
	}
}

// Telegram moves an album by one of its messages: one request is made, and
// the queue read once, whatever the reply tells of.
func TestScheduledAlbumMoves(t *testing.T) {
	ctx := t.Context()
	s := laterStore(t, filepath.Join(t.TempDir(), "history"), &laterServer{})
	date := int(time.Now().Add(time.Hour).Unix())
	album := func(date int) (rows []tg.MessageClass) {
		for id := 1; id <= 3; id++ {
			m := scheduledRow(id, date, "")
			m.SetGroupedID(7)
			rows = append(rows, m)
		}
		return rows
	}
	for _, m := range album(date) {
		if err := s.Handle(ctx, &tg.UpdateShort{Update: &tg.UpdateNewScheduledMessage{Message: m}}); err != nil {
			t.Fatal(err)
		}
	}
	edits, reads := 0, 0
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.MessagesEditMessageRequest:
			edits++
			return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewScheduledMessage{Message: album(r.ScheduleDate)[r.ID-1]}}}, nil
		case *tg.MessagesGetScheduledHistoryRequest:
			reads++
			return &tg.MessagesMessages{Messages: album(date + 60)}, nil
		}
		return nil, errors.New("unexpected request")
	})
	if err := s.EditScheduledMessage(ctx, 5, 1, model.ScheduledEdit{Schedule: model.Schedule{At: time.Unix(int64(date+60), 0)}}); err != nil {
		t.Fatal(err)
	}
	for _, m := range requireSchedule(t, s, "", "", "") {
		if m.Schedule.At.Unix() != int64(date+60) {
			t.Fatal("a part stayed behind")
		}
	}
	if edits != 1 || reads != 1 {
		t.Fatal(edits, reads)
	}
}
