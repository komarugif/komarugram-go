// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func TestParseInline(t *testing.T) {
	for _, s := range []string{" @bot x", "foo @bot x", "@1bot x", "@bob", "@юзер x", "@some.bot hi", "@a b", "@bot\ntext"} {
		if n, _ := parseInline(s, nil); n != "" {
			t.Errorf("%q resolved as %q", s, n)
		}
	}
	for s, want := range map[string]string{"@demo_BOT": "", "@demo_BOT ": "", "@demo_BOT  q": " q"} {
		if n, q := parseInline(s, nil); n != "demo_BOT" || q != want {
			t.Errorf("%q: %q, %q", s, n, q)
		}
	}
	if n, q := parseInline("@gif cat", []model.Entity{{Offset: 5, Length: 1}}); n != "gif" || q != "cat" {
		t.Fatal(n, q)
	}
	if n, _ := parseInline("@gif cat", []model.Entity{{Offset: 3, Length: 1}}); n != "" {
		t.Fatal("entity inside name")
	}
}

func (h *composerHarness) inlineQuery(t *testing.T, text string) {
	t.Helper()
	c := h.p.composer
	c.draft(h.chat).editor.SetText(text)
	h.frame()
	waitFor(t, "inline answer", func() { h.frame() }, func() bool {
		b := &c.inline
		return b.bot.ID != 0 && b.pending == nil && (b.restricted || b.due.IsZero())
	})
}

func TestInlineKeyboard(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	d := c.draft(h.chat)
	h.inlineQuery(t, "@demo_bot q")
	press := func(n key.Name) { h.router.Queue(key.Event{Name: n, State: key.Press}); h.frame() }
	press(key.NameReturn)
	if d.sending || d.editor.Text() != "@demo_bot q" {
		t.Fatal("Enter sent the query")
	}
	press(key.NameDownArrow)
	press(key.NameDownArrow)
	var confirm func()
	h.p.previewInline = func(m model.Message, send func()) {
		if m.Kind != model.MessagePhoto || m.Media == nil {
			t.Fatalf("preview %+v", m)
		}
		confirm = send
	}
	press(key.NameReturn)
	if confirm == nil || d.sending {
		t.Fatalf("no preview, selection %d", c.inline.selected)
	}
	press(key.NameEscape)
	if d.editor.Text() != "@demo_bot " {
		t.Fatal("cancel query", d.editor.Text())
	}
	confirm()
	if d.sending {
		t.Fatal("stale preview sent")
	}
	press(key.NameEscape)
	if d.editor.Text() != "" {
		t.Fatal("cancel bot", d.editor.Text())
	}
	h.inlineQuery(t, "@demo_bot q")
	press(key.NameDownArrow)
	press(key.NameReturn)
	waitFor(t, "inline send", func() { h.frame() }, func() bool { return !d.sending })
	messages := h.p.source.History(h.chat).Messages
	last := messages[len(messages)-1]
	if d.editor.Text() != "" || last.ViaBot != "demo_bot" || last.Text != "Ответ на запрос «q»" {
		t.Fatalf("draft %q, via %q, text %q", d.editor.Text(), last.ViaBot, last.Text)
	}
}

func TestInlinePages(t *testing.T) {
	h := newComposerHarness(t)
	h.inlineQuery(t, "@demo_bot q")
	c := h.p.composer
	b := &c.inline
	first := len(b.rows)
	b.list.ScrollTo(first - 1)
	waitFor(t, "next page", func() { h.frame() }, func() bool { return len(b.rows) > first })
	c.chooseInline(h.p, first+3)
	if c.draft(h.chat).sending {
		t.Fatal("game sent")
	}
	c.chooseInline(h.p, first)
	msg := c.draft(h.chat).pending
	if msg == nil || msg.Inline.QueryID != 2 || msg.Inline.Shown.Contact == nil {
		t.Fatal("wrong page or contact")
	}
}

func TestRenderInline(t *testing.T) {
	dir := os.Getenv("INLINE_PNG_DIR")
	if dir == "" {
		t.Skip("set INLINE_PNG_DIR")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir("../../..")
	for _, theme := range []string{"light", "dark"} {
		h := newComposerHarness(t)
		h.light = theme == "light"
		c := h.p.composer
		save := func(name string) {
			im := h.screenshot(t)
			f, err := os.Create(filepath.Join(dir, theme+"-"+name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err = png.Encode(f, im); err != nil {
				t.Fatal(err)
			}
		}
		c.draft(h.chat).editor.SetText("@demo_bot q")
		h.frame()
		save("loading")
		h.inlineQuery(t, "@demo_bot ")
		for range 20 {
			h.frame()
		}
		save("list")
		hoverLabel(t, &h.router, "Фотография")
		for range 16 {
			h.frame()
		}
		save("hover")
		first := len(c.inline.rows)
		c.inline.list.ScrollTo(4)
		h.frame()
		save("files")
		c.inline.list.ScrollTo(first - 1)
		waitFor(t, "second page", func() { h.frame() }, func() bool { return len(c.inline.rows) > first })
		c.inline.list.ScrollTo(first)
		h.frame()
		save("cards")
		c.inline.list.ScrollTo(len(c.inline.rows) - 1)
		h.frame()
		save("disabled")
		hoverLabel(t, &h.router, "Игра. Отправка этого результата пока не поддерживается")
		h.frame()
		h.now = h.now.Add(time.Second)
		h.frame()
		if c.inline.tips.shownAt.IsZero() {
			t.Fatal("no tooltip for disabled result")
		}
		save("tooltip")
		h.inlineQuery(t, "@empty_bot q")
		save("empty")
		h.chat = 7
		h.now = h.now.Add(time.Second)
		h.inlineQuery(t, "@demo_bot q")
		save("restricted")
	}
}

type inlineTestSource struct {
	*mockstore.Store
	asked chan context.Context
}

func (s inlineTestSource) CachedInlineResults(q model.InlineQuery) (model.InlineAnswer, bool) {
	if q.Query != "cached" {
		return model.InlineAnswer{}, false
	}
	return model.InlineAnswer{QueryID: 99, Results: []model.InlineResult{{ID: "fresh"}}}, true
}

func (s inlineTestSource) InlineResults(ctx context.Context, q model.InlineQuery) (model.InlineAnswer, error) {
	s.asked <- ctx
	<-ctx.Done()
	return model.InlineAnswer{QueryID: 1, Results: []model.InlineResult{{ID: "old"}}}, nil
}

func TestInlineDelayAndCancellation(t *testing.T) {
	s := inlineTestSource{mockstore.New(time.Now(), 0), make(chan context.Context, 1)}
	done := make(chan struct{}, 2)
	c := newMessageComposer(s, func() { done <- struct{}{} })
	defer c.cancel()
	c.chat = 2
	d := c.draft(c.chat)
	gtx := layout.Context{Now: time.Now(), Ops: new(op.Ops)}
	update := func() { c.updateInline(gtx, d, true) }
	wait := func() {
		t.Helper()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("inline request did not complete")
		}
	}
	d.editor.SetText("@demo_bot old")
	update()
	wait()
	gtx.Now = gtx.Now.Add(399 * time.Millisecond)
	update()
	if c.inline.pending != nil || len(s.asked) != 0 {
		t.Fatal("queried while typing")
	}
	gtx.Now = gtx.Now.Add(time.Millisecond)
	update()
	var ctx context.Context
	select {
	case ctx = <-s.asked:
	case <-time.After(5 * time.Second):
		t.Fatal("query not started")
	}
	d.editor.SetText("@demo_bot cached")
	update()
	if ctx.Err() == nil {
		t.Fatal("old query still running")
	}
	wait()
	update()
	if len(c.inline.rows) != 1 || c.inline.rows[0].result.ID != "fresh" {
		t.Fatal("late answer replaced cache hit")
	}
	d.editing = &model.Message{}
	update()
	if c.inline.active() {
		t.Fatal("inline while editing")
	}
}
