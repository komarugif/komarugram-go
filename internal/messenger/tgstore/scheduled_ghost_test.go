// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// The push and even a full refresh can beat the RPC that tells us which
// scheduled ID belongs to our random ID. Another device can choose the
// very same second. Only the acknowledged identity is a ghost send.
func TestScheduledGhostBeforeAcknowledgement(t *testing.T) {
	ctx := t.Context()
	s := laterStore(t, filepath.Join(t.TempDir(), "history"), &laterServer{})
	date := int(s.serverNow().Add(sendLaterAfter).Unix())
	ghost, manual := scheduledRow(1, date, "ghost"), scheduledRow(2, date, "manual")
	push := func(m *tg.Message) error {
		return s.Handle(ctx, &tg.UpdateShort{Update: &tg.UpdateNewScheduledMessage{Message: m}})
	}
	if err := push(scheduledRow(3, date, "existing")); err != nil {
		t.Fatal(err)
	}
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.MessagesGetScheduledHistoryRequest:
			return &tg.MessagesMessages{Messages: []tg.MessageClass{ghost, manual, scheduledRow(3, date, "existing")}}, nil
		case *tg.MessagesGetScheduledMessagesRequest:
			return &tg.MessagesMessages{Messages: []tg.MessageClass{ghost, manual}}, nil
		case *tg.MessagesSendMessageRequest:
			if err := push(ghost); err != nil {
				return nil, err
			}
			check := func() error {
				q, err := s.ScheduledMessages(ctx, 5)
				if err != nil {
					return err
				}
				existing := false
				for _, m := range q {
					if m.ID == 1 {
						return errors.New("ghost visible before acknowledgement")
					}
					existing = existing || m.ID == 3
				}
				if !existing {
					return errors.New("lost existing schedule")
				}
				return nil
			}
			if err := check(); err != nil {
				return nil, err
			}
			if err := s.RefreshScheduledMessages(ctx, 5); err != nil {
				return nil, err
			}
			if err := check(); err != nil {
				return nil, err
			}
			return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageID{RandomID: r.RandomID, ID: 1}, &tg.UpdateNewScheduledMessage{Message: ghost}}}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 30, Text: "ghost"}); err != nil {
		t.Fatal(err)
	}
	requireSchedule(t, s, "manual", "existing")
	s.SetGhost(model.Ghost{})
	if err := s.RefreshScheduledMessages(ctx, 5, 1, 2); err != nil {
		t.Fatal(err)
	}
	requireSchedule(t, s, "manual", "existing")
	wantTexts(t, "pending", onTheirWay(s), "ghost")
	if err := s.DeleteScheduledMessages(ctx, 5, []model.ScheduledID{1}); err == nil {
		t.Fatal("deleted ghost from schedule")
	}
	if err := s.Handle(ctx, &tg.UpdateShort{Update: &tg.UpdateDeleteScheduledMessages{Peer: ghost.PeerID, Messages: []int{2}}}); err != nil {
		t.Fatal(err)
	}
	wantTexts(t, "after manual deletion", onTheirWay(s), "ghost")
	requireSchedule(t, s, "existing")
	gone := &tg.UpdateDeleteScheduledMessages{Peer: ghost.PeerID, Messages: []int{1}}
	gone.SetSentMessages([]int{61})
	if err := s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{gone, sentUpdate(61, "ghost")}}); err != nil {
		t.Fatal(err)
	}
	wantTexts(t, "delivered", onTheirWay(s))
	requireSchedule(t, s, "existing")
}

func TestScheduledGhostAndFailedSchedule(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "history")
	l := &laterServer{}
	s := laterStore(t, path, l)
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 30, Text: "ghost"}); err != nil {
		t.Fatal(err)
	}
	s.history.mu.Lock()
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) { return nil, errors.New("SCHEDULE_TOO_MUCH") })
	s.history.mu.Unlock()
	rev := s.ScheduledRevision()
	when := model.Schedule{At: s.serverNow().Add(time.Hour)}
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 31, Text: "manual", Schedule: when}); err == nil {
		t.Fatal("accepted failed schedule")
	}
	check := func(s *Store) model.MessageKey {
		t.Helper()
		wantTexts(t, "pending", onTheirWay(s), "ghost")
		q := requireSchedule(t, s, "manual")
		if q[0].ID >= 0 || q[0].Message.SendError == "" || !q[0].Schedule.At.Equal(when.At) {
			t.Fatal("missing failed outbox item")
		}
		return model.MessageKey{AccountID: "a", ChatID: 5, MessageID: model.MessageID(q[0].ID)}
	}
	check(s)
	if rev == s.ScheduledRevision() {
		t.Fatal("failure did not update schedule")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = laterStore(t, path, l)
	key := check(s)
	rev = s.ScheduledRevision()
	s.RetryOutgoing(key)
	waitOutgoing(t, s, 1)
	if rev == s.ScheduledRevision() {
		t.Fatal("retry did not update schedule")
	}
	wantTexts(t, "pending after retry", onTheirWay(s), "ghost")
	q := requireSchedule(t, s, "")
	if q[0].ID != 2 || q[0].Schedule.At.Unix() != when.At.Unix() {
		t.Fatal("retried as ghost")
	}
}

// An ID belongs to one peer. A different chat can use it for an explicit
// schedule while a shared story is waiting across a restart.
func TestScheduledGhostStoryRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "history")
	l := &laterServer{}
	s := laterStore(t, path, l)
	if err := s.ShareStory(ctx, 5, model.StoryMessage(1), 5); err != nil {
		t.Fatal(err)
	}
	wantTexts(t, "shared story", onTheirWay(s), "")
	queued := model.ScheduledMessage{ID: 1, Schedule: model.Schedule{At: s.serverNow().Add(sendLaterAfter)}, Message: model.Message{Key: model.MessageKey{AccountID: "a", ChatID: 5}, Text: "stale push"}}
	if err := s.Cache().ReplaceScheduledMessages(ctx, 5, []model.ScheduledMessage{queued}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = laterStore(t, path, l)
	s.SetGhost(model.Ghost{})
	requireSchedule(t, s)
	wantTexts(t, "restored story", onTheirWay(s), "")
	other := scheduledRow(1, int(queued.Schedule.At.Unix()), "other")
	other.PeerID = &tg.PeerUser{UserID: 6}
	if err := s.Handle(ctx, &tg.UpdateShort{Update: &tg.UpdateNewScheduledMessage{Message: other}}); err != nil {
		t.Fatal(err)
	}
	if q, err := s.ScheduledMessages(ctx, 6); err != nil || len(q) != 1 || q[0].Message.Text != "other" {
		t.Fatal("unrelated schedule suppressed", q, err)
	}
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 43, Text: "manual", Schedule: model.Schedule{WhenOnline: true}}); err != nil {
		t.Fatal(err)
	}
	q := requireSchedule(t, s, "")
	if q[0].ID != 2 || !q[0].Schedule.WhenOnline {
		t.Fatal("manual send blocked by story")
	}
	wantTexts(t, "still waiting", onTheirWay(s), "")
	// No delivery update: the fallback check must not uncover the stale
	// cached push when the outbox releases the story ID.
	s.stopOutgoing()
	l.mu.Lock()
	delete(l.scheduled, 1)
	l.mu.Unlock()
	if err := s.checkLater(ctx, s.outbox.entries[0]); err != nil {
		t.Fatal(err)
	}
	q = requireSchedule(t, s, "")
	if q[0].ID != 2 {
		t.Fatal("stale ghost after missed delivery")
	}
}
