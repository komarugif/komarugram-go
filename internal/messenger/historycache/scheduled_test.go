// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

func TestScheduledMessagesSurviveReopen(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		t.Run(map[bool]string{true: "protected", false: "plain"}[encrypted], func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			p := protection(t, dir, encrypted)
			c := openProtected(t, dir, p)
			defer func() { c.Close() }()
			history := model.Message{Key: model.MessageKey{AccountID: "a", ChatID: 5, MessageID: 1}, Text: "already sent"}
			if err := c.SaveMessages(ctx, []model.Message{history}); err != nil {
				t.Fatal(err)
			}
			at := time.Unix(1_900_000_000, 0).UTC()
			m := model.ScheduledMessage{ID: 1, Schedule: model.Schedule{At: at, Repeat: 24 * time.Hour},
				Message: model.Message{Key: model.MessageKey{AccountID: "a", ChatID: 5}, Text: "moonrise", ReplyToMessageID: 1,
					Media: &model.MessageMedia{ID: "photo"}, Entities: []model.Entity{{Kind: "bold", Length: 4}}}}
			online := model.ScheduledMessage{ID: 2, Schedule: model.Schedule{WhenOnline: true}, Message: model.Message{Key: m.Message.Key, Text: "online"}}
			if err := c.ReplaceScheduledMessages(ctx, 5, []model.ScheduledMessage{online, m}); err != nil {
				t.Fatal(err)
			}
			other := m
			other.Message.Key.ChatID = 6
			if err := c.UpdateScheduledMessages(ctx, 6, []model.ScheduledMessage{other}, nil); err != nil {
				t.Fatal(err)
			}
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
			c = openProtected(t, dir, p)
			got, err := c.ScheduledMessages(ctx, 5)
			if err != nil || len(got) != 2 || got[0].ID != 1 || got[0].Schedule != m.Schedule || !got[1].Schedule.WhenOnline {
				t.Fatalf("after reopen: %+v, %v", got, err)
			}
			if msg := got[0].Message; msg.Key != m.Message.Key || msg.ReplyToMessageID != 1 || msg.Media == nil || msg.Media.ID != "photo" || len(msg.Entities) != 1 {
				t.Fatalf("lost content: %+v", msg)
			}
			if found, err := c.Search(ctx, Query{Text: "moonrise"}, 0, 10); err != nil || len(found) != 0 {
				t.Fatalf("scheduled message in search: %v, %v", found, err)
			}
			m.Message.Text = "changed"
			if err := c.UpdateScheduledMessages(ctx, 5, []model.ScheduledMessage{m}, []model.ScheduledID{2}); err != nil {
				t.Fatal(err)
			}
			// A bad snapshot must not wipe the previous one, even halfway through.
			for _, key := range []model.MessageKey{other.Message.Key, history.Key, {AccountID: "b", ChatID: 5}} {
				bad := m
				bad.Message.Key = key
				if err := c.ReplaceScheduledMessages(ctx, 5, []model.ScheduledMessage{online, bad}); err == nil {
					t.Fatalf("accepted key %+v", key)
				}
			}
			if got, err := c.ScheduledMessages(ctx, 5); err != nil || len(got) != 1 || got[0].Message.Text != "changed" {
				t.Fatalf("partial replacement: %+v, %v", got, err)
			}
			if err := c.ReplaceScheduledMessages(ctx, 5, nil); err != nil {
				t.Fatal(err)
			}
			if got, err := c.ScheduledMessages(ctx, 5); err != nil || len(got) != 0 {
				t.Fatalf("queue not cleared: %+v, %v", got, err)
			}
			if got, err := c.ScheduledMessages(ctx, 6); err != nil || len(got) != 1 || got[0].ID != 1 {
				t.Fatalf("other peer changed: %+v, %v", got, err)
			}
			if got, ok, err := c.Message(ctx, 5, 1); err != nil || !ok || got.Text != history.Text {
				t.Fatalf("history changed: %+v, %v", got, err)
			}
		})
	}
}
