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
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/audio"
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
	h.inlineAnswer(t, text)
	h.settleInline(t)
}

func (h *composerHarness) settleInline(t *testing.T) {
	t.Helper()
	waitFor(t, "inline panel height", func() { h.frame() }, func() bool {
		height := &h.p.composer.inline.height
		return height.value == height.target
	})
}

func (h *composerHarness) inlineAnswer(t *testing.T, text string) {
	t.Helper()
	c := h.p.composer
	c.draft(h.chat).editor.SetText(text)
	h.frame()
	waitFor(t, "inline answer", func() { h.frame() }, func() bool {
		b := &c.inline
		return b.bot.ID != 0 && b.pending == nil && (b.restricted || b.due.IsZero())
	})
}

func TestInlineCancelButton(t *testing.T) {
	h := newComposerHarness(t)
	h.inlineQuery(t, "@demo_bot q")
	c := h.p.composer
	clickLabel(t, &h.router, "Отменить запрос боту", 0)
	h.frame()
	h.waitInlineDefaults(t, "@demo_bot ", true)
	h.inlineQuery(t, "@demo_bot again")
	if !c.inlineVisible() || len(c.inline.rows) == 0 {
		t.Fatal("typing a new query did not reopen results")
	}
	clickLabel(t, &h.router, "Отменить запрос боту", 0)
	h.frame()
	clickLabel(t, &h.router, "Отменить запрос боту", 0)
	h.frame()
	if text := c.draft(h.chat).editor.Text(); text != "" || c.inline.active() {
		t.Fatalf("second click left draft %q, inline active %t", text, c.inline.active())
	}
}

func TestInlineEmptyAfterCancel(t *testing.T) {
	h := newComposerHarness(t)
	h.inlineQuery(t, "@empty_bot q")
	if !h.p.composer.inlineVisible() {
		t.Fatal("explicit query lost the no-results message")
	}
	h.inlineKey(key.NameEscape)
	h.waitInlineDefaults(t, "@empty_bot ", false)
	h.inlineKey(key.NameEscape)
	if h.p.composer.draft(h.chat).editor.Text() != "" {
		t.Fatal("second Escape did not clear the bot prefix")
	}
}

func (h *composerHarness) waitInlineDefaults(t *testing.T, prefix string, visible bool) {
	t.Helper()
	c := h.p.composer
	if text := c.draft(h.chat).editor.Text(); text != prefix {
		t.Fatalf("cancel left draft %q, want %q", text, prefix)
	}
	waitFor(t, "bot's default answer", h.drawInline, func() bool {
		b := &c.inline
		return b.query == "" && b.seen != nil
	})
	if c.inlineVisible() != visible || (len(c.inline.rows) > 0) != visible {
		t.Fatalf("default answer for %q: visible %t, rows %d", prefix, c.inlineVisible(), len(c.inline.rows))
	}
}

func TestInlineKeyboard(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	d := c.draft(h.chat)
	h.inlineQuery(t, "@demo_bot q")
	press := h.inlineKey
	press(key.NameReturn)
	if d.sending || d.editor.Text() != "@demo_bot q" {
		t.Fatal("Enter sent the query")
	}
	press(key.NameDownArrow)
	press(key.NameDownArrow)
	var confirm func()
	h.p.previewInline = func(g *inlinePreview) {
		m := g.opened
		if m.Kind != model.MessagePhoto || m.Media == nil {
			t.Fatalf("preview %+v", m)
		}
		confirm = func() { g.send(m.Key.MessageID) }
	}
	press(key.NameReturn)
	if confirm == nil || d.sending {
		t.Fatalf("no preview, selection %d", c.inline.selected)
	}
	press(key.NameEscape)
	h.waitInlineDefaults(t, "@demo_bot ", true)
	confirm()
	if d.sending {
		t.Fatal("stale preview sent")
	}
	press(key.NameEscape)
	if d.editor.Text() != "" || c.inline.active() {
		t.Fatalf("second Escape left draft %q, inline active %t", d.editor.Text(), c.inline.active())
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

func TestInlineRoundStripMixed(t *testing.T) {
	h := newComposerHarness(t)
	h.inlineQuery(t, "@demo_bot rounds")
	c := h.p.composer
	v := newMediaViewer(h.p.source, h.p.images, func() {})
	t.Cleanup(v.Destroy)
	h.p.previewInline = v.openInline
	c.actInline(h.p, 0, true)
	if !v.open || v.rounds != nil || v.items[0].Kind != model.MessagePhoto {
		t.Fatal("link thumbnail did not open its poster in the regular viewer")
	}
	v.Close()
	c.chooseInline(h.p, 2)
	if !v.open || v.rounds == nil {
		t.Fatal("link cards prevented the strip")
	}
	current := v.current
	page, err := h.p.source.(model.InlineBotSource).InlineResults(t.Context(), model.InlineQuery{Bot: mockstore.DemoInlineBot})
	if err != nil {
		t.Fatal(err)
	}
	c.inline.appendPage(page)
	v.inline.update(v)
	if v.rounds != nil || v.current != current || v.items[0].Kind != model.MessagePhoto {
		t.Fatal("mixed page did not restore the regular viewer at the same video message")
	}
	v.Close()
	c.chooseInline(h.p, 2)
	if !v.open || v.rounds != nil || v.current != current {
		t.Fatal("mixed media opened a strip")
	}
}

func TestInlineLinkClicks(t *testing.T) {
	for i, title := range []string{"Закат над озером", "Горные маршруты"} {
		t.Run(title, func(t *testing.T) {
			h := newComposerHarness(t)
			h.inlineQuery(t, "@demo_bot links")
			c := h.p.composer
			d := c.draft(h.chat)
			row := c.inline.rows[i]
			var preview *model.MessageMedia
			h.p.previewInline = func(g *inlinePreview) {
				preview = g.opened.Media
				want := title
				if row.result.URL != "" {
					want += " · example.com"
				}
				if got := g.caption(g.opened.Key.MessageID, localization.For("ru")); got != want {
					t.Fatalf("poster caption %q, want %q", got, want)
				}
			}
			clickLabel(t, &h.router, "Открыть "+title, 0)
			h.frame()
			if preview != row.result.Thumb || d.pending != nil {
				t.Fatal("thumbnail should only open the poster")
			}
			if row.result.Kind == model.InlineVideo {
				preview = nil
				h.inlineMenuAt(t, title)
				clickLabel(t, &h.router, "Открыть", 0)
				h.frame()
				if preview != row.result.Thumb || d.pending != nil {
					t.Fatal("Open should only preview the video poster")
				}
				waitFor(t, "closed link menu", h.drawInline, func() bool {
					return c.inline.menu.menu.bounds.Empty()
				})
			}
			preview = nil
			clickLabel(t, &h.router, title, 0)
			h.frame()
			if preview != nil || d.pending == nil || d.pending.Inline == nil || d.pending.Inline.ResultID != row.result.ID {
				t.Fatal("row should send the inline result directly")
			}
		})
	}
}

func (v *audioPlayer) silentAudio() {
	v.prepare = func(src audio.Source) (audioPlayback, error) {
		return &silentPlayback{src: src}, nil
	}
}

func (h *composerHarness) inlineAudio(t *testing.T) {
	t.Helper()
	h.p.audio.silentAudio()
	h.inlineQuery(t, "@demo_bot audio")
	waitFor(t, "second audio page", h.drawInline, func() bool { return len(h.p.composer.inline.songs) == 2 })
	h.settleInline(t)
}

// The middle of an audio row is now the seek area. Press the leading
// play/pause button when testing the toggle.
func (h *composerHarness) clickInlinePlay(t *testing.T, name string) {
	t.Helper()
	bounds := semanticsOf(&h.router).node(t, name).Desc.Bounds
	at := center(bounds)
	at.X = float32(bounds.Min.X + bounds.Dy()/2)
	queueClick(&h.router, at)
}

func TestInlineAudio(t *testing.T) {
	h := newComposerHarness(t)
	h.inlineAudio(t)
	v, c := h.p.audio, h.p.composer
	b := &c.inline
	d := c.draft(h.chat)
	h.clickInlinePlay(t, "Слушать Голосовое сообщение")
	h.frame()
	first := b.rows[0].audio.message
	waitAudio(t, "inline voice", func() bool { return v.state(first).playing })
	h.frame()
	h.clickInlinePlay(t, "Пауза Голосовое сообщение")
	h.frame()
	if s := v.state(first); !s.active || s.playing || d.sending || d.editor.Text() != "@demo_bot audio" {
		t.Fatal("click did not pause playback and preserve the draft")
	}
	if len(b.voices) != 3 {
		t.Fatal("expected a voice queue spanning both pages")
	}
	for _, next := range b.voices[1:] {
		v.skip(1)
		waitAudio(t, "next voice, skipping music", func() bool { return v.state(next).playing })
	}
	if _, after := v.around(); after {
		t.Fatal("inline voices continued into the chat")
	}
	h.inlineKey(key.NameDownArrow)
	h.inlineKey(key.NameDownArrow)
	h.inlineKey(key.NameReturn)
	waitAudio(t, "inline music", func() bool { return v.state(b.songs[0]).playing })
	_, songs, _, _ := v.queueView()
	if len(songs) != 2 || songs[1].Media.Title != "Утренний рейс" || d.sending {
		t.Fatal("Enter should play the music queue without sending")
	}
	v.skip(1)
	waitAudio(t, "second track", func() bool { return v.state(songs[1]).playing })
	h.inlineQuery(t, "@demo_bot other")
	if v.state(b.songs[0]).active || !v.state(songs[1]).playing {
		t.Fatal("another query took over the previous playback")
	}
	h.inlineQuery(t, "@demo_bot audio")
	b.list.ScrollTo(3)
	h.frame()
	waitFor(t, "send from second page", h.drawInline, func() bool { return len(b.songs) == 2 })
	b.list.ScrollTo(3)
	h.frame()
	clickLabel(t, &h.router, "Отправить Утренний рейс", 0)
	h.frame()
	if msg := d.pending; msg == nil || msg.Inline == nil || msg.Inline.QueryID != 2 || msg.Inline.ResultID != "morning" || msg.Inline.Shown.Kind != model.MessageMusic {
		t.Fatal("send button did not choose the original music result")
	}
}

func TestInlineAudioSeek(t *testing.T) {
	h := newComposerHarness(t)
	h.inlineAudio(t)
	c, v := h.p.composer, h.p.audio
	for i, name := range []string{"Голосовое сообщение", "Ночной трамвай"} {
		row := c.inline.rows[i].audio
		bounds := semanticsOf(&h.router).node(t, "Слушать "+name).Desc.Bounds
		at := center(bounds)
		at.X = float32(bounds.Max.X - row.player.width/4)
		queueClick(&h.router, at)
		h.frame()
		waitAudio(t, "seek on idle result", func() bool {
			s := v.state(row.message)
			return s.playing && s.progress > .65 && s.progress < .85
		})
		h.frame()
		h.settleInline(t)
		bounds = semanticsOf(&h.router).node(t, "Пауза "+name).Desc.Bounds
		at = center(bounds)
		h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
		h.frame()
		at.X = float32(bounds.Max.X - row.player.width*3/4)
		h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
		h.frame()
		if !row.player.pressed || row.player.drag > .35 {
			t.Fatal("drag did not preview the new position")
		}
		h.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
		h.frame()
		s := v.state(row.message)
		if !s.playing || s.progress < .15 || s.progress > .35 || c.draft(h.chat).sending {
			t.Fatalf("seek on playing result %s: %+v", name, s)
		}
	}
}

func TestInlineAudioReturn(t *testing.T) {
	h := newComposerHarness(t)
	h.inlineAudio(t)
	c, v := h.p.composer, h.p.audio
	d := c.draft(h.chat)
	last := c.inline.voices[2]
	c.chooseInline(h.p, len(c.inline.rows)-1)
	waitAudio(t, "last voice on second page", func() bool { return v.state(last).playing })
	v.seekTime(3 * time.Second)
	h.inlineKey(key.NameEscape)
	h.inlineKey(key.NameEscape)
	if c.inlineVisible() {
		t.Fatal("query still visible")
	}
	for _, draft := range []string{"", "draft to keep"} {
		d.editor.SetText(draft)
		h.frame()
		waitFor(t, "mini-player opened", h.drawInline, func() bool {
			height := &h.p.audioBar.height
			return height.value == height.target
		})
		clickLabel(t, &h.router, "После концерта", 0)
		h.frame()
		waitFor(t, "reopen current recording", h.drawInline, func() bool {
			return c.inlineVisible() && c.inline.selected == 4
		})
		h.settleInline(t)
		b := &c.inline
		if d.editor.Text() != "@demo_bot audio" || b.rows[b.selected].audio.message.Key != last.Key || b.rows[b.selected].queryID != 2 {
			t.Fatal("wrong query, recording or page")
		}
		s := v.state(last)
		if !s.playing || s.elapsed < 2900*time.Millisecond || d.sending {
			t.Fatal("return interrupted playback or sent the result")
		}
		pos := b.list.Position
		if b.rows[b.selected].line >= pos.First+pos.Count {
			t.Fatal("active result was not scrolled into view")
		}
		h.inlineKey(key.NameEscape)
		if draft == "" {
			h.inlineKey(key.NameEscape)
		}
		if d.editor.Text() != draft {
			t.Fatalf("restored draft %q, want %q", d.editor.Text(), draft)
		}
	}
}

func TestInlineAudioAppend(t *testing.T) {
	h := newComposerHarness(t)
	h.inlineAudio(t)
	b, v := &h.p.composer.inline, h.p.audio
	last := b.voices[len(b.voices)-1]
	h.p.composer.chooseInline(h.p, len(b.rows)-1)
	waitAudio(t, "last loaded recording", func() bool { return v.state(last).playing })
	file := &model.MessageMedia{ID: last.Media.ID, MIMEType: "audio/ogg; codecs=opus"}
	b.appendPage(model.InlineAnswer{QueryID: 3, Results: []model.InlineResult{{
		ID: "plain", Kind: model.InlineFile, ContentKind: model.MessageFile, Content: file, Title: "Recording",
		Message: model.Message{Text: "send text"},
	}}})
	h.frame()
	if _, after := v.around(); !after {
		t.Fatal("new results did not extend the active queue")
	}
	v.skip(1)
	waitAudio(t, "voice returned as a file", func() bool {
		m, state, _, _ := v.current()
		return state.playing && m.Kind == model.MessageVoice && m.Media.Title == "Recording" && m.Key != last.Key
	})
	if file.Title != "" || file.MIMEType != "audio/ogg; codecs=opus" {
		t.Fatal("playback edited the bot's original document")
	}
}

func TestInlineAudioGallery(t *testing.T) {
	h := newComposerHarness(t)
	h.p.audio.silentAudio()
	h.inlineQuery(t, "@gallery_bot q")
	c := h.p.composer
	clickLabel(t, &h.router, "Слушать Ночной трамвай", 0)
	h.frame()
	waitAudio(t, "gallery music", func() bool { return h.p.audio.state(c.inline.songs[0]).playing })
	if c.draft(h.chat).sending {
		t.Fatal("playing an audio tile sent the result")
	}
	clickLabel(t, &h.router, "Отправить Ночной трамвай", 0)
	h.frame()
	if msg := c.draft(h.chat).pending; msg == nil || msg.Inline == nil || msg.Inline.Shown.Kind != model.MessageMusic {
		t.Fatal("gallery send did not choose the audio result")
	}
}

func TestRenderInline(t *testing.T) { rendering(t, inlineRender) }

func inlineRender(t *testing.T) {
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
		c.draft(h.chat).editor.SetText("@")
		for range 20 {
			h.frame()
		}
		save("recent")
		hoverLabel(t, &h.router, "@gallery_bot")
		for range 16 {
			h.frame()
		}
		save("recent-hover")
		hoverLabel(t, &h.router, "Удалить из недавних @weather_bot")
		for range 16 {
			h.frame()
		}
		save("recent-remove")
		c.draft(h.chat).editor.SetText("@demo_bot q")
		h.frame()
		save("loading")
		h.inlineAnswer(t, "@demo_bot ")
		h.now = h.now.Add(heightDuration / 4)
		save("expanding")
		h.settleInline(t)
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
		c.draft(h.chat).editor.SetText("@demo_bot next")
		h.frame()
		h.now = h.now.Add(heightDuration / 4)
		save("shrinking")
		h.inlineQuery(t, "@weather_bot q")
		save("switch")
		hoverLabel(t, &h.router, "Настроить прогноз в боте")
		for range 16 {
			h.frame()
		}
		save("switch-hover")
		h.inlineQuery(t, "@weather_bot app")
		save("switch-app")
		// Hold new media requests so the loading frame does not race the decoder.
		h.p.media.SetQuiet(true)
		h.inlineQuery(t, "@gallery_bot q")
		save("gallery-loading")
		h.p.media.SetQuiet(false)
		h.drawInline()
		waitFor(t, "gallery thumbnails", h.drawInline, func() bool {
			return h.p.media.LoadingSeen() == 0
		})
		save("gallery")
		hoverLabel(t, &h.router, "Слушать Ночной трамвай")
		for range 16 {
			h.frame()
		}
		save("gallery-audio-hover")
		hoverLabel(t, &h.router, "Отправить Ночной трамвай")
		for range 16 {
			h.frame()
		}
		save("gallery-audio-send-hover")
		hoverLabel(t, &h.router, "Фотография")
		for range 16 {
			h.frame()
		}
		save("tile-hover")
		h.inlineMenuAt(t, "Фотография")
		hoverLabel(t, &h.router, "Открыть")
		for range 16 {
			h.frame()
		}
		save("photo-menu")
		h.inlineKey(key.NameEscape)
		h.inlineMenuAt(t, "Анимация")
		hoverLabel(t, &h.router, "Сохранить в GIF")
		for range 16 {
			h.frame()
		}
		save("gif-menu")
		h.inlineKey(key.NameEscape)
		h.inlineKey(key.NameDownArrow)
		h.inlineKey(key.NameRightArrow)
		for range 16 {
			h.frame()
		}
		save("tile-selected")
		c.inline.list.List.ScrollBy(0.5)
		h.drawInline()
		save("gallery-scrolled")
		clickLabel(t, &h.router, "Отменить запрос боту", 0)
		h.frame()
		h.waitInlineDefaults(t, "@gallery_bot ", true)
		h.settleInline(t)
		save("cancelled")
		clickLabel(t, &h.router, "Отменить запрос боту", 0)
		save("cleared")
		h.inlineQuery(t, "@empty_bot q")
		save("empty")
		h.inlineKey(key.NameEscape)
		h.waitInlineDefaults(t, "@empty_bot ", false)
		save("empty-cancelled")
		h.inlineQuery(t, "@demo_bot links")
		hoverLabel(t, &h.router, "Открыть Закат над озером")
		for range 16 {
			h.frame()
		}
		save("link-thumb-hover")
		hoverLabel(t, &h.router, "Горные маршруты")
		for range 16 {
			h.frame()
		}
		save("link-row-hover")
		h.withHeader = true
		h.inlineAudio(t)
		hoverLabel(t, &h.router, "Слушать Ночной трамвай")
		for range 16 {
			h.frame()
		}
		save("audio-hover")
		h.clickInlinePlay(t, "Слушать Голосовое сообщение")
		h.frame()
		v := h.p.audio
		waitAudio(t, "playing voice", func() bool { return v.state(c.inline.voices[0]).playing })
		v.seekTime(3 * time.Second)
		h.settleInline(t)
		hoverLabel(t, &h.router, "Отправить Голосовое сообщение")
		for range 24 {
			h.frame()
		}
		save("audio-send-hover")
		h.clickInlinePlay(t, "Слушать Ночной трамвай")
		h.frame()
		waitAudio(t, "playing music", func() bool { return v.state(c.inline.songs[0]).playing })
		v.seekTime(2 * time.Second)
		for range 24 {
			h.frame()
		}
		save("audio-music")
		next := c.inline.songs[1]
		v.skip(1)
		waitAudio(t, "second music result", func() bool { return v.state(next).playing })
		v.seekTime(3 * time.Second)
		h.inlineKey(key.NameEscape)
		h.inlineKey(key.NameEscape)
		clickLabel(t, &h.router, "Утренний рейс", 0)
		h.frame()
		waitFor(t, "restored inline track", h.drawInline, func() bool {
			return c.inlineVisible() && c.inline.selected == 3
		})
		h.settleInline(t)
		for range 16 {
			h.frame()
		}
		save("audio-return")
		v.stop()
		h.withHeader = false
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

func (h *composerHarness) inlineKey(k key.Name) {
	h.router.Queue(key.Event{Name: k, State: key.Press})
	h.frame()
}

func (h *composerHarness) inlineMenuAt(t *testing.T, label string) {
	t.Helper()
	at := hoverLabel(t, &h.router, label)
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	waitFor(t, "context menu of "+label, h.drawInline, func() bool {
		m := &h.p.composer.inline.menu
		return m.open && !m.menu.bounds.Empty()
	})
	for range 20 {
		h.frame()
	}
}

func (h *composerHarness) drawInline() { h.frame() }

func TestInlineGallery(t *testing.T) {
	h := newComposerHarness(t)
	h.inlineQuery(t, "@gallery_bot q")
	c := h.p.composer
	b := &c.inline
	if !b.gallery || len(b.grid.lines) < 2 || b.grid.lines[0].end < 2 {
		t.Fatal("missing gallery rows")
	}
	h.router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press}, key.Event{Name: key.NameRightArrow, State: key.Press})
	h.frame()
	if b.selected != 1 {
		t.Fatalf("right selected %d", b.selected)
	}
	h.inlineKey(key.NameLeftArrow)
	if b.selected != 0 {
		t.Fatalf("left selected %d", b.selected)
	}
	h.inlineKey(key.NameDownArrow)
	if b.rows[b.selected].line != 1 {
		t.Fatal("down did not reach the next line")
	}
	h.inlineKey(key.NameUpArrow)
	if b.rows[b.selected].line != 0 {
		t.Fatal("up did not reach the previous line")
	}
	var preview model.Message
	h.p.previewInline = func(g *inlinePreview) { preview = g.opened }
	h.inlineKey(key.NameReturn)
	if preview.Media == nil || c.draft(h.chat).sending {
		t.Fatal("Enter should preview media")
	}
	b.list.ScrollTo(len(b.grid.lines) - 1)
	waitFor(t, "second gallery page", h.drawInline, func() bool { return b.rows[len(b.rows)-1].queryID == 2 })
	b.list.ScrollTo(len(b.grid.lines) - 1)
	h.frame()
	h.inlineMenuAt(t, "Пейзаж")
	if b.rows[b.menu.index].queryID != 2 {
		t.Fatal("menu opened for another page")
	}
	clickLabel(t, &h.router, "Отправить", 0)
	h.frame()
	msg := c.draft(h.chat).pending
	if msg == nil || msg.Inline.QueryID != 2 || msg.Inline.Shown.Kind != model.MessagePhoto {
		t.Fatal("shortcut did not send the second page's photo")
	}
}

func TestInlineMenu(t *testing.T) {
	h := newComposerHarness(t)
	h.inlineQuery(t, "@demo_bot q")
	c := h.p.composer
	b := &c.inline
	h.inlineMenuAt(t, "Фотография")
	h.inlineKey(key.NameEscape)
	if b.menu.open || b.query != "q" {
		t.Fatal("Escape should only close the menu")
	}
	var preview model.Message
	h.p.previewInline = func(g *inlinePreview) { preview = g.opened }
	h.inlineMenuAt(t, "Фотография")
	clickLabel(t, &h.router, "Открыть", 0)
	h.frame()
	if preview.Kind != model.MessagePhoto || c.draft(h.chat).sending {
		t.Fatal("Open should only preview")
	}
	h.inlineQuery(t, "@gallery_bot q")
	h.inlineMenuAt(t, "Анимация")
	r := b.rows[b.menu.index].result
	clickLabel(t, &h.router, "Сохранить в GIF", 0)
	h.frame()
	saved := h.p.source.(model.SavedGIFStore)
	waitFor(t, "saved inline GIF", h.drawInline, func() bool { return saved.SavedGIF(r.Content.ID) })
	if c.draft(h.chat).sending {
		t.Fatal("saving sent the result")
	}
	h.inlineMenuAt(t, "Анимация")
	if len(semanticsOf(&h.router).controls(semantic.Button, "Сохранить в GIF")) != 0 {
		t.Fatal("already saved GIF offered again")
	}
	h.inlineQuery(t, "@gallery_bot changed")
	if b.menu.open {
		t.Fatal("old result menu survived new query")
	}
	// An unsaved web GIF has no input document for messages.saveGif.
	for _, row := range b.rows {
		if row.result.Title == "Анимация" {
			row.result.DocumentID = 0
			row.result.Content = &model.MessageMedia{ID: "web-gif"}
		}
	}
	h.inlineMenuAt(t, "Анимация")
	if len(semanticsOf(&h.router).controls(semantic.Button, "Сохранить в GIF")) != 0 {
		t.Fatal("web GIF offered for saving")
	}
	preview = model.Message{}
	clickLabel(t, &h.router, "Фотография", 0)
	h.frame()
	if b.menu.open || c.draft(h.chat).sending || preview.Media != nil {
		t.Fatal("outside click should only dismiss the menu")
	}
}

func TestInlineSuggestions(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	d := c.draft(h.chat)
	typeText := func(text string) {
		d.editor.SetText(text)
		h.frame()
	}
	for _, text := range []string{"hi @", "@demo bot", "@unrelated"} {
		typeText(text)
		if c.suggesting() {
			t.Fatalf("unexpected suggestions for %q", text)
		}
	}
	typeText("@")
	if len(c.suggestions.rows) != 3 {
		t.Fatal("no suggestions for @")
	}
	h.inlineKey(key.NameEscape)
	if c.suggesting() || d.editor.Text() != "@" {
		t.Fatal("escape changed draft or kept list")
	}
	typeText("@Ga")
	if len(c.suggestions.rows) != 1 {
		t.Fatal("not filtered")
	}
	h.inlineKey(key.NameDownArrow)
	h.inlineKey(key.NameReturn)
	if d.sending || d.editor.Text() != "@gallery_bot " {
		t.Fatalf("keyboard: %q", d.editor.Text())
	}
	waitFor(t, "inline mode", h.drawInline, func() bool { return c.inline.gallery })
	typeText("@")
	clickLabel(t, &h.router, "Удалить из недавних @demo_bot", 0)
	waitFor(t, "remove recent", h.drawInline, func() bool { return len(c.suggestions.rows) == 2 })
	clickLabel(t, &h.router, "@weather_bot", 0)
	h.frame()
	if d.editor.Text() != "@weather_bot " || d.sending {
		t.Fatalf("click: %q", d.editor.Text())
	}
}
