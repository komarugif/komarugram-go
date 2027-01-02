// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

type secretForward struct {
	msgs    []model.Message
	to      int64
	options model.ForwardOptions
}

// secretDemo is the demo with secret chats to forward to.
type secretDemo struct {
	*mockstore.Store
	now  time.Time
	sent chan secretForward
	err  error
}

func (d *secretDemo) SecretRecipients(context.Context) []model.Chat {
	return []model.Chat{
		{ID: model.SecretDialogID(91), Kind: model.KindSecret, SecretPeer: 2, Title: "Анна Смирнова", LastTime: d.now},
		{ID: model.SecretDialogID(92), Kind: model.KindSecret, SecretPeer: 5, Title: "Мария Константиновна Преображенская", LastTime: d.now.Add(-time.Minute)},
	}
}

func (d *secretDemo) ForwardToSecret(_ context.Context, msgs []model.Message, to int64, options model.ForwardOptions) error {
	if d.err == nil {
		d.sent <- secretForward{msgs, to, options}
	}
	return d.err
}

// secretForwardOf is forwardOf with secret chats among those to pick.
func (h *columnHarness) secretForwardOf(chat int64, is ...func(model.Message) bool) (*forwardPicker, *secretDemo) {
	h.t.Helper()
	h.a.open(chatPick{ID: chat})
	p := h.a.history
	waitFor(h.t, "open chat", h.frame, func() bool { return p.chat == chat && len(p.messages) > 0 })
	latest := h.now
	for _, c := range p.chats() {
		if c.LastTime.After(latest) {
			latest = c.LastTime
		}
	}
	if old, ok := p.source.(*secretDemo); ok {
		p.source = old.Store
	}
	demo := &secretDemo{Store: p.source.(*mockstore.Store), now: latest.Add(time.Minute), sent: make(chan secretForward, 4)}
	p.source = demo
	h.t.Cleanup(func() { p.source = demo.Store })
	f := h.forwardOf(chat, is...)
	waitFor(h.t, "the secret chats", h.frame, func() bool { return len(f.secret) == 2 })
	h.frames(2)
	return f, demo
}

func (h *columnHarness) pickSecret(f *forwardPicker, n int) model.Chat {
	c := f.secret[n]
	f.rows[c.ID].click.Click()
	h.frame()
	return c
}

func TestForwardToSecretChat(t *testing.T) {
	skipFrames(t)
	h := newColumnHarness(t, image.Pt(1000, 800))
	f, demo := h.secretForwardOf(2, isText)
	l := h.a.catalog()
	targets := h.a.history.forwardTargets(h.context(), l)
	if i := slices.IndexFunc(targets, isSecret); i < 0 || targets[i].ID != f.secret[0].ID {
		t.Fatal("no secret chat among those to pick")
	}
	c := h.pickSecret(f, 0)
	f.next.click.Click()
	h.frames(2)
	if !h.shows(l.Format("history.forward_confirm_secret", map[string]string{"chat": "Анна Смирнова"})) || !h.shows(l.T("history.forward_secret_hint")) {
		t.Fatal("the question does not tell of a secret chat")
	}
	if !f.options.DropAuthor || f.preview.msgs[0].ForwardFromID != 0 || f.preview.msgs[0].ForwardName != "" {
		t.Fatal("a copy is shown with its author")
	}
	// An ordinary chat beside it takes the choice back.
	f.back.click.Click()
	h.frames(2)
	i := slices.IndexFunc(targets, func(c model.Chat) bool { return c.Kind == model.KindUser })
	f.rows[targets[i].ID].click.Click()
	h.frame()
	f.next.click.Click()
	h.frames(2)
	if f.options.DropAuthor || !h.shows(l.T("history.forward_secret_hint")) {
		t.Fatal("the ordinary chat gets a copy too")
	}
	f.confirm.click.Click()
	h.frame()
	waitFor(t, "the forward", h.frame, func() bool { return !f.busy })
	got := <-demo.sent
	if got.to != c.ID || len(got.msgs) != 1 || got.msgs[0].Text == "" || !got.options.Schedule.IsZero() {
		t.Fatalf("sent %+v", got)
	}

	// The menu of Send has no date for it.
	f, demo = h.secretForwardOf(2, isText)
	h.pickSecret(f, 1)
	f.next.click.Click()
	h.frames(2)
	if m := f.sendMenu; m != nil {
		m.show(h.context(), sendTarget{source: demo, allowed: true, undated: true})
		h.frames(30)
		if h.shows(l.T("schedule.message")) || !h.shows(l.T("schedule.silent")) {
			t.Fatal("a date is offered")
		}
		m.silent.click.Click()
		h.frame()
		waitFor(t, "the silent forward", h.frame, func() bool { return !f.busy && len(demo.sent) == 1 })
		if got := <-demo.sent; !got.options.Silent {
			t.Fatal("sent with sound")
		}
	} else {
		t.Fatal("no menu of Send")
	}

	// What the protocol lacks is refused as the chat is picked.
	f, demo = h.secretForwardOf(2, isText)
	f.parts = []model.Message{{Key: model.MessageKey{ChatID: 2, MessageID: 9}, Kind: model.MessagePoll, Text: "?"}}
	h.pickSecret(f, 0)
	if len(f.chosen) != 0 || f.modal.toast.text != l.T("history.forward_secret_refused") {
		t.Fatal("a poll goes to a secret chat", f.modal.toast.text)
	}

	// A story has no secret chats to go to.
	f.noSecret = true
	f.open(h.context())
	h.frames(3)
	if len(f.secret) != 0 || f.secrets != nil {
		t.Fatal("secret chats for a story")
	}

	f, demo = h.secretForwardOf(2, isText)
	demo.err = model.ErrMediaTooLarge
	h.pickSecret(f, 0)
	f.next.click.Click()
	h.frame()
	f.confirm.click.Click()
	h.frame()
	waitFor(t, "the refusal", h.frame, func() bool { return !f.busy })
	h.frame()
	if want := l.T("history.forward_failed") + ": " + l.T("secret_chat.too_large"); f.modal.toast.text != want {
		t.Fatalf("told %q", f.modal.toast.text)
	}
}

func TestByLastTime(t *testing.T) {
	at := func(n int) time.Time { return time.Unix(int64(n), 0) }
	chats := []model.Chat{{ID: 1, Pinned: true, LastTime: at(1)}, {ID: 2, LastTime: at(9)}, {ID: 3, LastTime: at(5)}}
	private := []model.Chat{{ID: 10, Pinned: true}, {ID: 11, LastTime: at(7)}, {ID: 12, LastTime: at(2)}}
	var ids []int64
	for _, c := range model.ByLastTime(chats, private) {
		ids = append(ids, c.ID)
	}
	if !slices.Equal(ids, []int64{1, 10, 2, 11, 3, 12}) {
		t.Fatal(ids)
	}
}

func TestRenderForwardSecret(t *testing.T) { rendering(t, forwardSecretRender) }

func forwardSecretRender(t *testing.T) {
	dir := os.Getenv("FORWARD_SEVERAL_PNG_DIR")
	if dir == "" {
		t.Skip("set FORWARD_SEVERAL_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, screen := range []struct {
		name string
		size image.Point
		dark bool
	}{{"light", image.Pt(1000, 800), false}, {"dark", image.Pt(1000, 800), true}, {"phone", phoneSize, false}} {
		h := newColumnHarness(t, screen.size)
		h.dark = screen.dark
		shoot := func(name string) {
			t.Helper()
			h.frames(40)
			img, err := renderSnapshot(&h.ops, h.size)
			if err != nil {
				t.Fatal(err)
			}
			var b bytes.Buffer
			if err := png.Encode(&b, img); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "forward-secret-"+name+"-"+screen.name+".png"), b.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		f, _ := h.secretForwardOf(3, isText, isAlbum)
		c := h.pickSecret(f, 0)
		hoverLabel(t, &h.router, h.a.catalog().T("secret_chat.title")+", "+f.secret[1].Title)
		shoot("pick")
		f.next.click.Click()
		h.frame()
		shoot("one")
		f.back.click.Click()
		h.frames(2)
		h.pickChats(f, 3)
		if !slices.ContainsFunc(f.chosen, func(x model.Chat) bool { return x.ID == c.ID }) {
			f.rows[c.ID].click.Click()
			h.frame()
		}
		f.next.click.Click()
		h.frame()
		shoot("several")
	}
}
