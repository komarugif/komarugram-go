// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"slices"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

// The menu of Send of a secret chat offers to send without sound and no date:
// its messages go now or wait for the peer alone.
func TestSecretSendMenu(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		p := &h.a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		d := p.store.(*privateDemo)
		h.frame()
		c, l := p.page.composer, h.a.catalog()
		silently := func(m *sendMenu, button string) {
			t.Helper()
			waitFor(t, "the button of Send", h.frame, func() bool { return h.shows(button) })
			h.idle(500 * 1e6)
			h.mouse(center(semanticsOf(&h.router).node(t, button).Desc.Bounds), pointer.ButtonSecondary)
			h.frame()
			if !m.open {
				t.Fatal("no menu over " + button)
			}
			if h.shows(l.T("schedule.message")) || h.shows(l.T("schedule.online")) {
				t.Fatal("a date is offered")
			}
			h.idle(500 * 1e6)
			// Escape closes the menu, not the chat.
			h.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
			h.frame()
			h.frame()
			if m.open || p.screen != "chat" {
				t.Fatal("Escape did not close the menu alone")
			}
			h.idle(500 * 1e6)
			h.mouse(center(semanticsOf(&h.router).node(t, button).Desc.Bounds), pointer.ButtonSecondary)
			h.frame()
			h.idle(500 * 1e6)
			m.silent.click.Click()
			h.frame()
		}
		sent := func(n int) secretchat.Operation {
			t.Helper()
			waitFor(t, "sending", h.frame, func() bool { return len(d.operations) == n && p.results == nil && !c.draft(p.chat.ID).sending })
			return d.operations[n-1]
		}

		draft := c.draft(p.chat.ID)
		draft.editor.SetText("тише")
		c.textChanged(draft)
		h.frame()
		silently(&c.sendMenu, l.T("composer.send"))
		if o := sent(1); o.Text != "тише" || !o.Silent {
			t.Fatalf("text sent as %+v", o)
		}
		draft = c.draft(p.chat.ID)
		draft.editor.SetText("громче")
		c.textChanged(draft)
		h.frame()
		c.send.click.Click()
		h.frame()
		if o := sent(2); o.Silent {
			t.Fatal("the choice stayed for the next message")
		}

		c.files.addPaths(c, boxPaths(t, "photo"), false)
		waitFor(t, "the file", h.frame, c.files.ready)
		silently(&c.files.sendMenu, l.T("composer.send"))
		if o := sent(3); o.Kind != secretchat.SendFiles || !o.Silent {
			t.Fatalf("file sent as %+v", o)
		}

		c.form = attachPlace + 1
		c.title.SetText("55,75")
		c.path.SetText("37.62")
		h.idle(500 * 1e6)
		silently(&c.sendMenu, l.T("composer.send"))
		if o := sent(4); len(o.Files) != 1 || o.Files[0].Place == nil || !o.Silent {
			t.Fatalf("place sent as %+v", o)
		}
	})
}

// Custom emoji are picked, pasted and sent in a secret chat as in others, but
// for a paid one the account may not send, which goes as the ordinary one.
func TestSecretCustomEmoji(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		p := &h.a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		d := p.store.(*privateDemo)
		h.frame()
		c := p.page.composer
		emoji := func(id int64) model.Entity {
			return model.Entity{Kind: model.EntityEmoji, Length: 2, DocumentID: id}
		}
		bold := model.Entity{Kind: model.EntityBold, Offset: 3, Length: 2}
		rich := model.RichText{Text: "🙂 да", Entities: []model.Entity{emoji(1), bold}}
		send := func(n int) []model.Entity {
			t.Helper()
			c.send.click.Click()
			waitFor(t, "sending", h.frame, func() bool { return len(d.operations) == n && p.results == nil && !c.draft(p.chat.ID).sending })
			return d.operations[n-1].Entities
		}

		copyRich(layout.Context{Ops: new(op.Ops), Source: h.router.Source()}, rich, nil)
		draft := c.draft(p.chat.ID)
		h.router.Source().Execute(key.FocusCmd{Tag: &draft.editor})
		h.frame()
		h.router.Queue(key.Event{Name: "V", Modifiers: key.ModShortcut, State: key.Press})
		h.frame()
		h.router.ClipboardRequested()
		h.router.Queue(pasteData(clipboard.TypeText, rich.Text))
		h.frame()
		if got := send(1); !slices.Equal(got, rich.Entities) {
			t.Fatalf("pasted and sent %+v", got)
		}

		d.paid = map[int64]bool{2: true}
		draft = c.draft(p.chat.ID)
		draft.editor.SetText(rich.Text)
		c.textChanged(draft)
		draft.entities = []model.Entity{emoji(2), bold}
		h.frame()
		if got := send(2); !slices.Equal(got, []model.Entity{bold}) {
			t.Fatalf("a paid emoji went as %+v", got)
		}

		page, err := p.data.Picker(t.Context(), model.PickerRequest{Tab: model.PickerEmoji, Query: "грин"})
		if err != nil || len(page.Items) != 1 || page.Items[0].DocumentID != 1 {
			t.Fatal("searched emoji", page.Items, err)
		}
		c.tab, c.pickerOpen = model.PickerEmoji, true
		c.choose(h.context(), page.Items[0])
		if draft = c.draft(p.chat.ID); len(draft.entities) != 1 || draft.entities[0].DocumentID != 1 {
			t.Fatalf("picked %+v", draft.entities)
		}
		c.pickerOpen = false

		// The menu of a message names the sets of its emoji, and opens them.
		d.history = slices.Clone(d.history)
		d.history[0].Text, d.history[0].Entities = "🙂 one set", []model.Entity{emoji(1), emoji(2)}
		d.history[1].Text, d.history[1].Entities = "🙂 two sets", []model.Entity{emoji(1), emoji(5)}
		p.dirty = true
		waitFor(t, "the messages", h.frame, func() bool {
			return p.results == nil && len(p.page.messages) > 1 && len(p.page.messages[1].Entities) == 2
		})
		m := &p.page.messageMenu
		packs := func(i int) {
			t.Helper()
			h.messageMenu(p.page, i)
			waitFor(t, "the sets of the message", h.frame, func() bool { return slices.Contains(m.shown, actionEmojiPacks) })
			h.idle(time.Second)
			m.item(actionEmojiPacks).click.Click()
			h.frame()
		}
		packs(0)
		if s := &p.page.stickers; !s.modal.Shown() || s.ref.ShortName != "TestCats" || !p.busy(h.a) {
			t.Fatal("the set did not open")
		}
		p.page.stickers.stop()
		h.frame()
		packs(1)
		if e := &p.page.emojiPacks; !e.modal.Shown() || len(e.refs) != 2 || !p.busy(h.a) {
			t.Fatal("the sets did not open")
		}
		h.idle(time.Second)
		h.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
		h.frame()
		if p.screen != "chat" || !p.page.emojiPacks.modal.closing && p.page.emojiPacks.modal.Shown() {
			t.Fatal("Escape did not close the sets alone")
		}
	})
}

// messageMenu opens the menu of message i of p.
func (h *columnHarness) messageMenu(p *chatPage, i int) {
	h.t.Helper()
	for y := range h.size.Y {
		if p.rowAt(float32(y)) == i {
			p.openMenu(h.context(), f32.Pt(60, float32(y+20)), 0, 100)
			h.frame()
			return
		}
	}
	h.t.Fatal("the message is not in view")
}

// What a secret chat asks over the window is answered with the keyboard.
func TestSecretKeyboard(t *testing.T) {
	skipFrames(t)
	w := newKeyWindow(t, section{kind: sectionAll})
	p := &w.app.secrets
	*p = *demoSecretPage("discard", secretchat.Established)
	d := p.store.(*privateDemo)
	w.frames(3)
	if !w.focused(p) {
		t.Fatal("the question has no keyboard")
	}
	w.press(key.NameReturn)
	w.until("the chat closed", func() bool { return len(d.actions) == 1 && p.results == nil })
	if d.actions[0] != secretchat.Discard {
		t.Fatal(d.actions)
	}

	*p = *demoSecretPage("timer", secretchat.Established)
	d = p.store.(*privateDemo)
	w.frames(3)
	w.press(key.NameDownArrow)
	w.press(key.NameDownArrow)
	w.frames(2)
	w.press(key.NameReturn)
	w.until("a period chosen", func() bool { return p.screen == "chat" && p.results == nil && len(d.operations) > 0 })
	if d.operations[0].Kind != secretchat.SetTTL {
		t.Fatalf("%+v", d.operations)
	}
}
