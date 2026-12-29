// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"testing"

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

// A custom emoji copied elsewhere is an ordinary one in a secret chat, and the
// rest of the formatting stays.
func TestSecretPasteFormatting(t *testing.T) {
	p := demoSecretPage("chat", secretchat.Established)
	defer p.clear()
	h := newComposerHarness(t)
	h.click(150, 680)
	c := h.p.composer
	rich := model.RichText{Text: "🙂 да", Entities: []model.Entity{{Kind: model.EntityEmoji, Length: 2, DocumentID: 7}, {Kind: model.EntityBold, Offset: 3, Length: 2}}}
	copyRich(layout.Context{Ops: new(op.Ops), Source: h.router.Source()}, rich, nil)
	for _, chat := range []int64{h.chat, p.chat.ID} {
		c.chat = chat
		d := c.draft(chat)
		h.chat = chat
		h.frame()
		h.router.Source().Execute(key.FocusCmd{Tag: &d.editor})
		h.frame()
		h.router.Queue(key.Event{Name: "V", Modifiers: key.ModShortcut, State: key.Press})
		h.frame()
		h.router.ClipboardRequested()
		h.router.Queue(pasteData(clipboard.TypeText, rich.Text))
		h.frame()
		want := 2
		if model.IsSecretDialog(chat) {
			want = 1
		}
		if d.editor.Text() != rich.Text || len(d.entities) != want || d.entities[len(d.entities)-1].Kind != model.EntityBold {
			t.Fatalf("chat %d: %q %+v", chat, d.editor.Text(), d.entities)
		}
	}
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
