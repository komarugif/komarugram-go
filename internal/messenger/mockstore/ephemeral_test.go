// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

func TestEphemeralDemo(t *testing.T) {
	s := New(time.Now(), 0)
	s.AddEphemeral()
	h, _ := s.HistorySince(DemoEphemeral, 0)
	if len(h.Messages) != 4 || h.Messages[3].Ephemeral == nil || !h.Messages[3].Ephemeral.CanReply || len(s.PinnedMessages(DemoEphemeral)) != 0 {
		t.Fatal("missing initial conversation")
	}
	if err := s.Send(t.Context(), DemoEphemeral, model.OutgoingMessage{ReplyTo: h.Messages[3].Key.MessageID, Text: "check", RandomID: 1}); err != nil {
		t.Fatal(err)
	}
	next, changed := s.HistorySince(DemoEphemeral, h.Revision)
	if !changed || len(next.Messages) != 6 || len(s.History(DemoEphemeral).Messages) != 2 {
		t.Fatal("private reply published")
	}
	if err := s.DeleteMessages(t.Context(), DemoEphemeral, []model.MessageID{h.Messages[3].Key.MessageID}, false); err != nil {
		t.Fatal(err)
	}
	for _, chat := range s.Chats() {
		if chat.ID == DemoEphemeral && chat.Last.ID != 2 {
			t.Fatal("private preview")
		}
	}
}
