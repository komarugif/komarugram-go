// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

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

func TestScheduledRequestsNeverFallBackToImmediateSend(t *testing.T) {
	ctx := context.Background()
	s := laterStore(t, filepath.Join(t.TempDir(), "history"), &laterServer{})
	when := model.Schedule{WhenOnline: true}
	if err := s.QueueMessage(ctx, 5, model.OutgoingMessage{RandomID: 1, Text: "later", Schedule: when}); !errors.Is(err, errScheduleUnsupported) {
		t.Fatal("outgoing message:", err)
	}
	if err := s.ForwardMessagesWithOptions(ctx, 5, []model.MessageID{1}, 5, model.ForwardOptions{Schedule: when}); !errors.Is(err, errScheduleUnsupported) {
		t.Fatal("forward:", err)
	}
	if rows, err := s.Cache().Outgoing(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("explicit schedule reached the ghost queue: %d rows, %v", len(rows), err)
	}
}
