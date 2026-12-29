// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

// secretRow is the middle of the row of secret chat id in the list.
func (h *columnHarness) secretRow(id int) f32.Point {
	h.t.Helper()
	p := &h.a.secrets
	i := slices.IndexFunc(p.dialogs, func(d *secretDialog) bool { return d.state.ID == id })
	if i < 0 {
		h.t.Fatal("no row of the chat", id)
	}
	label := h.a.catalog().T("secret_chat.title") + ", " + p.dialogs[i].Title
	n := 0
	for _, d := range p.dialogs[:i] {
		if d.Title == p.dialogs[i].Title {
			n++
		}
	}
	return h.middle(label, n)
}

func (h *columnHarness) secretMenu(id int) *chatRowMenu {
	h.t.Helper()
	h.mouse(h.secretRow(id), pointer.ButtonSecondary)
	h.frame()
	m := &h.a.chats.menu
	if !m.open || m.id != model.SecretDialogID(id) {
		h.t.Fatal("no menu of the chat", id)
	}
	return m
}

func TestSecretRowMenu(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		p, ask, l := &h.a.secrets, &h.a.secretRemoval, h.a.catalog()
		*p = *demoSecretChoices()
		d := p.store.(*privateDemo)
		for i := range d.other {
			// All among the first of the list, on the screen.
			d.other[i].LastDate = time.Now().Unix() - int64(i)
		}
		p.leave()
		h.frame()
		waitFor(t, "the list", h.frame, func() bool { return !p.dirty && p.results == nil })
		done := func(what string) {
			t.Helper()
			waitFor(t, what, h.frame, func() bool { return !ask.busy && !ask.modal.Shown() && !p.dirty && p.results == nil })
		}

		// The items follow the state of the chat, and Escape closes the menu.
		for id, want := range map[int][]chatRowAction{
			91: {chatRowPin, chatRowClear, chatRowDelete},
			92: {chatRowDelete},
			95: {chatRowDelete},
		} {
			if m := h.secretMenu(id); !slices.Equal(m.shown, want) {
				t.Fatal("the menu of the chat", id, m.shown)
			}
			h.escape()
			if h.a.chats.menu.open {
				t.Fatal("Escape left the menu open")
			}
		}
		h.mouse(h.secretRow(96), pointer.ButtonSecondary)
		if h.a.chats.menu.open {
			t.Fatal("a menu with nothing in it, of a chat being closed")
		}

		h.secretMenu(91)
		h.tap(l.T("chat_row.pin"))
		done("the pin")
		if c := p.dialog(model.SecretDialogID(91)); !c.Pinned {
			t.Fatal("the chat is not pinned")
		}

		// Nothing is done before it is asked, and nothing after a refusal.
		var pictured []int64
		draw := ask.avatar
		ask.avatar = func(gtx layout.Context, id int64, kind model.ChatKind, title string, size unit.Dp) layout.Dimensions {
			pictured = append(pictured, id)
			return draw(gtx, id, kind, title, size)
		}
		h.secretMenu(91)
		h.tap(l.T("secret_chat.flush"))
		h.frame()
		if !h.shows(l.T("secret_chat.flush_hint")) || p.screen != "" {
			t.Fatal("clearing is not asked about over the list")
		}
		if len(pictured) == 0 || pictured[0] != 2 {
			t.Fatal("the picture is not of the person", pictured)
		}
		h.escape()
		done("the refusal")
		if len(d.operations) != 0 {
			t.Fatal("cleared without a word")
		}
		h.secretMenu(91)
		h.tap(l.T("secret_chat.flush"))
		h.frame()
		h.tap(l.T("delete.confirm"))
		done("the clearing")
		if len(d.operations) != 1 || d.operations[0].Kind != secretchat.ClearHistory {
			t.Fatal("not cleared", d.operations)
		}

		// A chat is closed for both and leaves the list at once.
		d.actions = nil
		h.secretMenu(93)
		h.tap(l.T("secret_chat.remove"))
		h.frame()
		if !h.shows(l.T("secret_chat.discard_hint")) {
			t.Fatal("nothing tells that the chat closes for both")
		}
		h.tap(l.T("delete.confirm"))
		done("the deletion")
		if !slices.Equal(d.actions, []secretchat.Action{secretchat.Discard, secretchat.Discard}) || p.dialog(model.SecretDialogID(93)) != nil {
			t.Fatal("the chat stayed", d.actions)
		}

		// The other side is not told without a connection. A closed chat has
		// nobody to tell.
		d.actions, d.offline = nil, true
		h.frame()
		h.secretMenu(94)
		h.tap(l.T("secret_chat.remove"))
		h.frame()
		ask.confirm.click.Click()
		h.frame()
		if ask.busy || len(d.actions) != 0 || !h.shows(l.T("secret_chat.offline")) {
			t.Fatal("deleted without a connection")
		}
		h.escape()
		done("the refusal")
		h.secretMenu(95)
		h.tap(l.T("secret_chat.remove"))
		h.frame()
		h.tap(l.T("delete.confirm"))
		done("the removal of a closed chat")
		if !slices.Equal(d.actions, []secretchat.Action{secretchat.Discard}) || p.dialog(model.SecretDialogID(95)) != nil {
			t.Fatal("the closed chat stayed", d.actions)
		}
	})
}

// Beside the list an open secret chat keeps its place: Escape closes the menu
// and the question, not the chat, and a chat deleted closes.
func TestSecretRowMenuOverChat(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, image.Pt(1000, 800))
		p, l := &h.a.secrets, h.a.catalog()
		*p = *demoSecretChoices()
		d := p.dialogs[slices.IndexFunc(p.dialogs, func(d *secretDialog) bool { return d.state.ID == 91 })]
		p.open(d.Chat, d.state, "chat")
		waitFor(t, "the chat", h.frame, func() bool { return p.inChat() && p.page != nil && p.results == nil && !p.dirty })
		h.secretMenu(91)
		h.escape()
		if h.a.chats.menu.open || !p.inChat() {
			t.Fatal("Escape closed the chat, not the menu")
		}
		h.secretMenu(91)
		h.tap(l.T("secret_chat.remove"))
		h.frame()
		h.escape()
		waitFor(t, "the refusal", h.frame, func() bool { return !h.a.secretRemoval.modal.Shown() })
		if !p.inChat() {
			t.Fatal("Escape closed the chat, not the question")
		}
		h.secretMenu(91)
		h.tap(l.T("secret_chat.remove"))
		h.frame()
		h.tap(l.T("delete.confirm"))
		waitFor(t, "the chat to close", h.frame, func() bool { return !p.inChat() && p.dialog(model.SecretDialogID(91)) == nil })
	})
}

func TestRenderSecretRowMenu(t *testing.T) {
	dir := os.Getenv("ACCOUNTS_PNG_DIR")
	if dir == "" {
		t.Skip("set ACCOUNTS_PNG_DIR")
	}
	rendering(t, func(t *testing.T) {
		for _, dark := range []bool{false, true} {
			h := newColumnHarness(t, phoneSize)
			h.dark = dark
			p, l := &h.a.secrets, h.a.catalog()
			suffix := ".png"
			if dark {
				suffix = "-dark.png"
			}
			*p = *demoSecretChoices()
			p.leave()
			h.frame()
			waitFor(t, "the list", h.frame, func() bool { return !p.dirty && p.results == nil })
			save := func(name string) {
				t.Helper()
				img, err := renderSnapshot(&h.ops, h.size)
				if err != nil {
					t.Fatal(err)
				}
				var b bytes.Buffer
				if err := png.Encode(&b, img); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "private-row-"+name+suffix), b.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			h.secretMenu(91)
			hoverLabel(t, &h.router, l.T("secret_chat.remove"))
			h.frames(20)
			save("menu")
			h.tap(l.T("secret_chat.remove"))
			h.frames(20)
			save("delete")
			h.escape()
			h.frames(20)
			p.store.(*privateDemo).offline = true
			h.secretMenu(91)
			h.tap(l.T("secret_chat.remove"))
			h.frames(20)
			save("delete-offline")
		}
	})
}
