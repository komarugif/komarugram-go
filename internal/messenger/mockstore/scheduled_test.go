// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

func TestScheduledDemo(t *testing.T) {
	ctx := context.Background()
	at := time.Unix(1_900_000_000, 0)
	s := New(at, 0)
	before := s.History(2)
	chats := s.Chats()
	for _, msg := range []model.OutgoingMessage{
		{RandomID: 1, Text: "online", Schedule: model.Schedule{WhenOnline: true}},
		{RandomID: 2, Text: "later", ReplyTo: 1, Schedule: model.Schedule{At: at.Add(time.Hour)}},
		{RandomID: 2, Text: "later", ReplyTo: 1, Schedule: model.Schedule{At: at.Add(time.Hour)}},
	} {
		if err := s.Send(ctx, 2, msg); err != nil {
			t.Fatal(err)
		}
	}
	opts := model.ForwardOptions{Schedule: model.Schedule{At: at}, DropAuthor: true}
	source := s.History(3).Messages[0]
	if err := s.ForwardMessagesWithOptions(ctx, 3, []model.MessageID{source.Key.MessageID}, 2, opts); err != nil {
		t.Fatal(err)
	}
	if h := s.History(2); h.Revision != before.Revision || len(h.Messages) != len(before.Messages) || !reflect.DeepEqual(chats, s.Chats()) {
		t.Fatal("scheduling changed history or chat previews")
	}
	got, err := s.ScheduledMessages(ctx, 2)
	if err != nil || len(got) != 3 || got[0].ID != 3 || got[0].Message.Text != source.Text || got[0].Message.ForwardFromID != 0 ||
		got[1].Message.ReplyToMessageID != 1 || !got[2].Schedule.WhenOnline {
		t.Fatalf("unexpected queue: %+v, %v", got, err)
	}
	for _, item := range got {
		if item.Message.Key.ChatID != 2 || item.Message.Key.MessageID != 0 || item.Message.Sending {
			t.Fatalf("history identity in schedule: %+v", item)
		}
	}
	if err := s.Send(ctx, 2, model.OutgoingMessage{RandomID: 3, Text: "now"}); err != nil {
		t.Fatal(err)
	}
	if h := s.History(2); len(h.Messages) != len(before.Messages)+1 || h.Messages[len(before.Messages)].Text != "now" {
		t.Fatal("the queue blocked an ordinary message")
	}
}

func TestScheduledDemoFiles(t *testing.T) {
	ctx := context.Background()
	at := time.Unix(1_900_000_000, 0)
	s := New(at, 0)
	file := filepath.Join(t.TempDir(), "example.txt")
	if err := os.WriteFile(file, []byte("example"), 0600); err != nil {
		t.Fatal(err)
	}
	out := model.OutgoingMessage{RandomID: 1, Schedule: model.Schedule{At: at}, Files: &model.OutgoingFiles{Paths: []string{file}, Documents: true}}
	if err := s.Send(ctx, 1, out); err != nil {
		t.Fatal(err)
	}
	out.RandomID, out.Schedule = 2, model.Schedule{}
	if err := s.Send(ctx, 1, out); err != nil {
		t.Fatal(err)
	}
	got, err := s.ScheduledMessages(ctx, 1)
	h := s.History(1)
	last := h.Messages[len(h.Messages)-1]
	if err != nil || len(got) != 1 || got[0].Message.Media == nil || last.Media == nil || got[0].Message.Media.ID == last.Media.ID {
		t.Fatalf("scheduled and ordinary files should have distinct media: %+v, %v", got, err)
	}
}

func TestScheduledDemoActions(t *testing.T) {
	ctx := context.Background()
	at := time.Unix(1_900_000_000, 0)
	s := New(at, 0)
	before := len(s.History(2).Messages)
	add := func(id int64) {
		t.Helper()
		if err := s.Send(ctx, 2, model.OutgoingMessage{RandomID: id, Text: "queued", Schedule: model.Schedule{At: at}}); err != nil {
			t.Fatal(err)
		}
	}
	add(1)
	add(2)
	text := "new"
	if err := s.EditScheduledMessage(ctx, 2, 2, model.ScheduledEdit{Text: &text, Schedule: model.Schedule{WhenOnline: true}}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteScheduledMessages(ctx, 2, []model.ScheduledID{1}); err != nil {
		t.Fatal(err)
	}
	add(3)
	queue, err := s.ScheduledMessages(ctx, 2)
	if err != nil || len(queue) != 2 || queue[0].ID != 3 || queue[1].ID != 2 || !queue[1].Schedule.WhenOnline {
		t.Fatalf("queue after deletion: %+v, %v", queue, err)
	}
	if err := s.SendScheduledMessages(ctx, 2, []model.ScheduledID{1, 2}); err == nil {
		t.Fatal("stale selection was sent")
	}
	if err := s.SendScheduledMessages(ctx, 2, []model.ScheduledID{2}); err != nil {
		t.Fatal(err)
	}
	h := s.History(2)
	if len(h.Messages) != before+1 || h.Messages[before].Text != "new" || h.Messages[before].Key.MessageID != h.Messages[before-1].Key.MessageID+1 {
		t.Fatal("wrong message delivered")
	}
}
