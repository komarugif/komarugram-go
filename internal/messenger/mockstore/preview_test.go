// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

// A message sent becomes the chat's last as a whole: the list's preview
// keeps nothing of the one before, whose italic once fell on the new text
// at the old offsets ("Привет из бра*узера!*"), nor its sender in a group.
func TestDemoSentMessageReplacesPreview(t *testing.T) {
	s := New(time.Now(), 0)
	ctx := context.Background()
	chat := func(id int64) model.Chat {
		for _, c := range s.Chats() {
			if c.ID == id {
				return c
			}
		}
		t.Fatalf("no chat %d", id)
		return model.Chat{}
	}
	const anna, team = 2, 3
	if len(chat(anna).Last.Entities) == 0 || chat(team).Last.Sender == "" {
		t.Fatal("the demo's chats no longer begin with a formatted message and one of a sender")
	}
	for i, id := range []int64{anna, team} {
		if err := s.Send(ctx, id, model.OutgoingMessage{RandomID: int64(i + 1), Text: "Привет из браузера! Ёжик"}); err != nil {
			t.Fatal(err)
		}
		last := chat(id).Last
		if last.Text != "Привет из браузера! Ёжик" || len(last.Entities) != 0 || last.Sender != "" || !last.Sent {
			t.Errorf("chat %d: preview after sending: %+v", id, last)
		}
	}
	entities := []model.Entity{{Kind: model.EntityItalic, Offset: 7, Length: 2}}
	if err := s.Send(ctx, anna, model.OutgoingMessage{RandomID: 3, Text: "Пока и до завтра", Entities: entities}); err != nil {
		t.Fatal(err)
	}
	if last := chat(anna).Last; len(last.Entities) != 1 || last.Entities[0] != entities[0] {
		t.Errorf("the preview lost the formatting of its own message: %+v", last)
	}
}
