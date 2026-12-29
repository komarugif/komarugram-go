// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"testing"

	"gioui.org/f32"
	"gioui.org/layout"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

// What waits to be sent has the clock, a file on its way for minutes too. The
// mark of a failure is for what goes no further by itself.
func TestSecretPendingState(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		p := &h.a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		d := p.store.(*privateDemo)
		d.history = append(d.history, secretchat.Message{LocalID: 4, RandomID: 47, Outgoing: true, Attachment: demoPendingFile()})
		show := func(change func(*secretchat.Chat), offline bool, want model.SendState) {
			t.Helper()
			d.state.Stuck, d.state.Kept, d.offline = false, false, offline
			change(&d.state)
			p.dirty = true
			h.frame()
			waitFor(t, "the state", h.frame, func() bool {
				if p.results != nil || len(p.page.messages) != 5 {
					return false
				}
				return model.MessageSendState(p.page.messages[4], p.page.kind, p.page.readOutbox) == want
			})
			// Either way the menu, which tries again or deletes it, opens.
			at := f32.Point{}
			for y := range h.size.Y {
				if p.page.rowAt(float32(y)) == 4 {
					at.Y = float32(y)
				}
			}
			p.page.openMenu(layout.Context{Ops: &h.ops, Now: h.now}, at, 0, 0)
			if !p.page.messageMenu.open || p.page.messageMenu.id != 4 {
				t.Fatal("no menu of a message that waits")
			}
			p.page.messageMenu.open = false
		}
		none := func(*secretchat.Chat) {}
		stuck := func(c *secretchat.Chat) { c.Stuck = true }
		show(none, false, model.SendSending)
		show(stuck, false, model.SendFailed)
		show(stuck, true, model.SendSending) // it goes on with the connection
		show(none, false, model.SendSending)
		show(func(c *secretchat.Chat) { c.Kept = true }, false, model.SendFailed)
	})
}

func demoPendingFile() *secretchat.Attachment {
	return &secretchat.Attachment{Kind: model.MessageFile, Media: &model.MessageMedia{ID: "secret/demo", FileName: "example.pdf", Size: 15323}}
}
