// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gio-mw/widget/scroll"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/miniapps"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

func (h *walletApp) inlineFrame(router *input.Router) func(layout.Context) {
	return func(gtx layout.Context) {
		a := h.app
		gtx.Source = router.Source()
		a.window.Motion.Frame(gtx)
		a.Update(gtx)
		a.Layout(gtx)
		router.Frame(gtx.Ops)
	}
}

func TestInlineAudioReturnFromAnotherChat(t *testing.T) {
	h := newWalletApp(t, image.Pt(1100, 900))
	a := h.app
	var router input.Router
	frame := h.inlineFrame(&router)
	draw := func() { frame(h.context()) }
	a.openSection(h.context(), folderSection(0, false))
	a.open(chatPick{ID: 2})
	draw()
	p := a.history
	p.audio.silentAudio()
	c := p.composer
	c.draft(2).editor.SetText("@demo_bot audio")
	waitFor(t, "inline music", draw, func() bool { return len(c.inline.songs) == 2 })
	c.chooseInline(p, 1)
	waitAudio(t, "first track", func() bool { return p.audio.state(c.inline.songs[0]).playing })
	p.audio.skip(1)
	song := c.inline.songs[1]
	waitAudio(t, "track chosen from mini-player", func() bool { return p.audio.state(song).playing })
	a.open(chatPick{ID: 3})
	draw()
	waitFor(t, "mini-player in another chat", draw, func() bool {
		return c.chat == 3 && p.audioBar.height.value > 0 && p.audioBar.height.value == p.audioBar.height.target
	})
	c.draft(3).editor.SetText("keep this")
	draw()
	clickLabel(t, &router, "Утренний рейс", 0)
	draw()
	waitFor(t, "original chat and active track", draw, func() bool {
		return a.selected == 2 && c.chat == 2 && c.inline.selected == 3
	})
	if c.inline.rows[3].audio.message.Key != song.Key || !p.audio.state(song).playing || c.draft(3).editor.Text() != "keep this" {
		t.Fatal("wrong playback or draft after returning to inline music")
	}
}

func TestInlinePreviewNavigation(t *testing.T) {
	dir := inlineRenderDir(t)
	h := newWalletApp(t, image.Pt(1100, 900))
	a := h.app
	var router input.Router
	frame := h.inlineFrame(&router)
	draw := func() { frame(h.context()) }
	press := func(name key.Name) {
		router.Queue(key.Event{Name: name, State: key.Press})
		draw()
	}
	a.openSection(h.context(), folderSection(0, false))
	a.open(chatPick{ID: 2})
	draw()
	c, v := a.history.composer, a.viewer
	d := c.draft(2)
	d.editor.SetText("@gallery_bot q")
	waitFor(t, "gallery", draw, func() bool { return len(c.inline.rows) > 0 })
	clickLabel(t, &router, "Фотография", 0)
	draw()
	check := func(kind model.MessageKind) {
		t.Helper()
		items, _, _, _, _ := v.snapshot()
		if !v.open || len(items) == 0 || items[v.currentIndex(items)].Kind != kind || d.sending {
			t.Fatalf("expected preview of %v among %d items", kind, len(items))
		}
	}
	check(model.MessagePhoto)
	press(key.NameRightArrow)
	check(model.MessageGIF)
	press(key.NameRightArrow)
	check(model.MessageVideo) // Skip the sticker.
	semanticsOf(&router).node(t, "Видео · 0:36")
	press(key.NameLeftArrow)
	check(model.MessageGIF)
	press(key.NameEnd)
	waitFor(t, "next page in the viewer", draw, func() bool {
		return c.inline.rows[len(c.inline.rows)-1].queryID == 2
	})
	press(key.NameEnd)
	check(model.MessagePhoto)
	items, _, _, _, _ := v.snapshot()
	last := c.inline.rows[len(c.inline.rows)-1]
	thumb := v.thumbState[items[len(items)-1].Key]
	if thumb == nil || items[len(items)-1].Media != last.result.Content {
		t.Fatal("last preview missing from the thumbnail strip")
	}
	press(key.NameLeftArrow)
	check(model.MessageGIF)
	semanticsOf(&router).node(t, "Анимация")
	if dir != "" {
		h.render(filepath.Join(dir, "gallery-preview.png"), frame)
	}
	thumb.click.Click()
	draw()
	check(model.MessagePhoto)
	semanticsOf(&router).node(t, "Пейзаж")
	v.inlineButton.Click()
	draw()
	if v.open || d.pending == nil || d.pending.Inline == nil || d.pending.Inline.QueryID != last.queryID || d.pending.Inline.ResultID != last.result.ID {
		t.Fatal("Send did not choose the displayed result of the second page")
	}
	if d.pending.Inline.Shown == nil || d.pending.Inline.Shown.Text != "" {
		t.Fatal("preview caption changed the outgoing photo")
	}
}

func TestInlineRoundStrip(t *testing.T) {
	dir := inlineRenderDir(t)
	fixedScrollScales(t)
	h := newWalletApp(t, image.Pt(1100, 900))
	a := h.app
	var router input.Router
	frame := h.inlineFrame(&router)
	draw := func() { frame(h.context()) }
	a.openSection(h.context(), folderSection(0, false))
	a.open(chatPick{ID: 2})
	draw()
	c, v := a.history.composer, a.viewer
	d := c.draft(2)
	d.editor.SetText("@demo_bot rounds")
	waitFor(t, "video messages and link cards", draw, func() bool {
		b := &c.inline
		return len(b.rows) >= 9 && b.height.value == b.height.target
	})
	clickLabel(t, &router, "Кружок 2 0:36", 0)
	draw()
	if !v.open || v.inline == nil || v.rounds == nil {
		t.Fatal("expected a strip of video messages")
	}
	strip := v.rounds
	settle := func(n int) {
		t.Helper()
		if !v.open || v.currentIndex(v.items) != n-1 || d.sending || v.closing.requested {
			t.Fatalf("expected video message %d, got index %d", n, v.currentIndex(v.items))
		}
		waitFor(t, "centred video message", draw, func() bool { return strip.position == float32(n-1) })
	}
	settle(2)
	for _, m := range v.items {
		if m.Kind != model.MessageVideo {
			t.Fatal("link poster entered the strip")
		}
	}
	clickLabel(t, &router, "Открыть Кружок 3", 0)
	draw()
	if dir != "" {
		for range 4 {
			draw()
		}
		h.render(filepath.Join(dir, "rounds-moving.png"), frame)
	}
	settle(3)
	semanticsOf(&router).node(t, "Кружок 3 · Закат над озером  0:36")
	if dir != "" {
		hoverLabel(t, &router, "Открыть Кружок 4")
		draw()
		h.render(filepath.Join(dir, "rounds-hover.png"), frame)
	}
	// A drag starting on the player switches items without playing it.
	var played model.MessageID
	v.videoEngine = func(model.Message) string { return videoExternal }
	v.play = func(_ layout.Context, m model.Message, _ time.Duration, _ localization.Catalog) {
		played = m.Key.MessageID
	}
	middle := layout.FPt(h.size.Div(2))
	for i, source := range []pointer.Source{pointer.Mouse, pointer.Touch} {
		to := middle.Sub(f32.Pt(float32(h.size.X)/6, 0))
		router.Queue(pointer.Event{Kind: pointer.Press, Source: source, Position: middle, Buttons: pointer.ButtonPrimary})
		draw()
		router.Queue(pointer.Event{Kind: pointer.Move, Source: source, Position: to, Buttons: pointer.ButtonPrimary})
		draw()
		router.Queue(pointer.Event{Kind: pointer.Release, Source: source, Position: to})
		draw()
		settle(4 + i)
	}
	waitFor(t, "more circles", draw, func() bool { return len(v.items) == 14 })
	if played != 0 {
		t.Fatal("drag started playback")
	}
	router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: middle, Scroll: f32.Pt(0, -scroll.NotchPixels), Wheel: true})
	draw()
	settle(4)
	queueClick(&router, middle)
	draw()
	if played != v.current {
		t.Fatal("centre click did not play the current video message")
	}
	router.Queue(key.Event{Name: key.NameEnd, State: key.Press})
	draw()
	settle(14)
	semanticsOf(&router).node(t, "Кружок 14 · 0:36")
	v.inlineButton.Click()
	draw()
	if v.open || d.pending == nil || d.pending.Inline == nil || d.pending.Inline.QueryID != 2 || d.pending.Inline.ResultID != "14" || d.pending.Inline.Shown == nil || d.pending.Inline.Shown.Kind != model.MessageRound {
		t.Fatal("strip sent the wrong video message")
	}
	if d.pending.Inline.Shown.Text != "" {
		t.Fatal("the result label became part of the outgoing message")
	}
}

// Enter sends the result the viewer shows, of a gallery and of the strip of
// video messages, as the viewer's button does; not the Enter that opened the
// viewer, however it is held.
func TestInlineEnterSends(t *testing.T) {
	press, release := key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release}
	for query, strip := range map[string]bool{"@gallery_bot q": false, "@demo_bot rounds": true} {
		t.Run(query, func(t *testing.T) {
			h := newWalletApp(t, image.Pt(1100, 900))
			a := h.app
			var router input.Router
			frame := h.inlineFrame(&router)
			draw := func() { frame(h.context()) }
			keys := func(events ...event.Event) {
				router.Queue(events...)
				draw()
				draw()
			}
			a.openSection(h.context(), folderSection(0, false))
			a.open(chatPick{ID: 2})
			draw()
			c, v := a.history.composer, a.viewer
			d := c.draft(2)
			waitFor(t, "the message field to take the keyboard", draw, func() bool { return router.Source().Focused(&d.editor) })
			d.editor.SetText(query)
			waitFor(t, "results", draw, func() bool { return len(c.inline.rows) > 1 && c.inline.height.value == c.inline.height.target })
			choose := func() {
				t.Helper()
				waitFor(t, "the message field to take the keyboard back", draw, func() bool { return !v.open && router.Source().Focused(&d.editor) })
				for c.inline.selected < 0 || !c.inline.rows[c.inline.selected].mediaResult() || strip && c.inline.rows[c.inline.selected].result.ContentKind != model.MessageRound {
					keys(key.Event{Name: key.NameDownArrow, State: key.Press})
				}
				keys(press)
				if !v.open || v.inline == nil || (v.rounds != nil) != strip {
					t.Fatal("Enter in the field did not open the viewer")
				}
			}
			for name, held := range map[string][][]event.Event{
				"let go":        {{release}},
				"repeated once": {{press}, {release}},
				"repeated":      {{press}, {press}, {press}, {release}},
				// X11 tells a repeat as the key let go and pressed at once.
				"repeated by X11": {{release, press}, {release, press}, {release}},
			} {
				choose()
				for _, events := range held {
					keys(events...)
				}
				if !v.open || d.sending {
					t.Fatalf("the Enter that opened the viewer sent the result: %s", name)
				}
				keys(key.Event{Name: key.NameEscape, State: key.Press}, key.Event{Name: key.NameEscape, State: key.Release})
				waitFor(t, "the viewer to close", draw, func() bool { return !v.open })
			}
			choose()
			keys(release)
			keys(key.Event{Name: key.NameRightArrow, State: key.Press})
			// On another button Enter is that one's.
			router.Source().Execute(key.FocusCmd{Tag: &v.close})
			draw()
			keys(press)
			if d.sending {
				t.Fatal("Enter on another button sent the result")
			}
			router.Source().Execute(key.FocusCmd{Tag: &v.keys})
			draw()
			shown := c.inline.rows[v.current-1]
			keys(press)
			if !v.open || d.sending {
				t.Fatal("Enter sent the result before it was let go")
			}
			// One frame: the demo has sent it by the next.
			router.Queue(release)
			draw()
			if v.open || d.pending == nil || d.pending.Inline == nil || d.pending.Inline.QueryID != shown.queryID || d.pending.Inline.ResultID != shown.result.ID {
				t.Fatal("Enter did not send the result shown")
			}
		})
	}
}

func TestInlineRoundPreview(t *testing.T) {
	dir := inlineRenderDir(t)
	h := newWalletApp(t, image.Pt(1100, 900))
	a := h.app
	var router input.Router
	frame := h.inlineFrame(&router)
	draw := func() { frame(h.context()) }
	a.openSection(h.context(), folderSection(0, false))
	a.open(chatPick{ID: 2})
	draw()
	c := a.history.composer
	d := c.draft(2)
	d.editor.SetText("@demo_bot round")
	waitFor(t, "round video result", draw, func() bool { return len(c.inline.rows) == 1 })
	clickLabel(t, &router, "Видеосообщение 0:36", 0)
	draw()
	v := a.viewer
	items, _, _, _, _ := v.snapshot()
	if !v.open || len(items) != 1 || v.inline == nil || v.rounds != nil || d.sending {
		t.Fatal("expected a single preview awaiting confirmation")
	}
	m := items[0]
	poster, ok := v.viewerTarget(m)
	if !ok || m.Kind != model.MessageVideo || m.Media == nil || m.Media.Thumbnail == nil || poster.Media == nil || poster.Media.ID != m.Media.Thumbnail.ID {
		t.Fatal("viewer must decode the thumbnail and play the document as video")
	}
	waitFor(t, "video poster", draw, func() bool {
		status := v.full.StatusFit(poster, false, h.size, false)
		if status.Err != nil {
			t.Fatal(status.Err)
		}
		return status.Frame != nil
	})
	if dir != "" {
		h.render(filepath.Join(dir, "round-preview.png"), frame)
	}
	v.inlineButton.Click()
	draw()
	if d.pending == nil || d.pending.Inline == nil || d.pending.Inline.Shown == nil || d.pending.Inline.Shown.Kind != model.MessageRound {
		t.Fatal("preview changed the outgoing video message")
	}
}

func TestInlineViaUnwrapped(t *testing.T) {
	h := newMenuHarness(t, func(_ *menuStore, messages []model.Message) {
		m := &messages[1]
		m.Kind, m.Text = model.MessageText, "👍"
		m.ViaBotID, m.ViaBot = mockstore.DemoInlineBot, "demo_bot"
	})
	var opened string
	h.page.openViaBot = func(_ layout.Context, id int64, name string) {
		if id == mockstore.DemoInlineBot {
			opened = name
		}
	}
	h.frame()
	clickLabel(t, &h.router, "via @demo_bot", 0)
	h.frame()
	if opened != "demo_bot" {
		t.Fatalf("unwrapped attribution opened %q", opened)
	}
}

func inlineRenderDir(t *testing.T) string {
	t.Helper()
	skipFrames(t)
	dir := os.Getenv("INLINE_PNG_DIR")
	if dir != "" {
		var err error
		dir, err = filepath.Abs(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir("../../..")
	return dir
}

func TestInlineSwitchAndShare(t *testing.T) { renderingWith(t, "INLINE_PNG_DIR", inlineSwitchAndShare) }

func inlineSwitchAndShare(t *testing.T) {
	dir := inlineRenderDir(t)
	for _, theme := range []string{"light", "dark"} {
		if theme == "dark" && dir == "" {
			break
		}
		h := newWalletApp(t, image.Pt(1100, 900))
		if theme == "dark" {
			if err := h.prefs.SetTheme(preferences.ThemeDark); err != nil {
				t.Fatal(err)
			}
		}
		a := h.app
		var router input.Router
		frame := h.inlineFrame(&router)
		draw := func() { frame(h.context()) }
		settle := func() {
			for range 28 {
				draw()
			}
		}
		a.openSection(h.context(), folderSection(0, false))
		a.open(chatPick{ID: 2})
		draw()
		const bot = mockstore.DemoWeatherBot
		a.startInline(bot, "forecast")
		waitFor(t, "private conversation", draw, func() bool { return a.selected == bot })
		a.switchInline(h.context(), bot, model.InlineQueryButton{Query: "Москва"})
		draw()
		if got := a.history.composer.draft(2).editor.Text(); a.selected != 2 || got != "@weather_bot Москва" || len(a.inline.returns) != 0 {
			t.Fatalf("return to %d with %q", a.selected, got)
		}
		a.switchInline(h.context(), bot, model.InlineQueryButton{Peers: model.InlineChat, Query: "London"})
		settle()
		pick := func(label string) {
			t.Helper()
			controls := semanticsOf(&router).controls(semantic.CheckBox, label)
			if len(controls) != 1 {
				t.Fatalf("found %d rows for %q", len(controls), label)
			}
			queueClick(&router, center(controls[0].Desc.Bounds))
			draw()
		}
		for _, excluded := range []string{"Погодный бот", "Анна Смирнова", "Соседи по дому"} {
			if len(semanticsOf(&router).controls(semantic.CheckBox, excluded)) != 0 {
				t.Fatalf("unexpected recipient %q", excluded)
			}
		}
		pick("Команда разработки")
		draw()
		if got := a.history.composer.draft(3).editor.Text(); a.selected != 3 || got != "@weather_bot London" || a.inline.dialog != nil {
			t.Fatalf("picker to %d with %q", a.selected, got)
		}
		// The page opened in chat 3. Switching without chat_types uses
		// that conversation even after the user visited another one.
		a.open(chatPick{ID: 2})
		draw()
		a.handleInlineApp(h.context(), miniapps.InlineRequest{
			Launch: model.WebViewRequest{Bot: bot, Chat: 3},
			Switch: model.InlineQueryButton{SamePeer: true, Query: "Paris"},
		})
		draw()
		if got := a.history.composer.draft(3).editor.Text(); a.selected != 3 || got != "@weather_bot Paris" {
			t.Fatalf("app returned to %d with %q", a.selected, got)
		}
		result := make(chan string, 1)
		req := miniapps.InlineRequest{Launch: model.WebViewRequest{Bot: bot, Chat: 3}, Context: t.Context(), MessageID: "forecast", Result: result}
		start := func() {
			a.handleInlineApp(h.context(), req)
			waitFor(t, "forecast preview", draw, func() bool { return a.inline.dialog != nil && a.inline.dialog.choice != nil })
			settle()
		}
		finish := func(want string) {
			waitFor(t, "Mini App reply", draw, func() bool { return len(result) > 0 })
			if got := <-result; got != want || a.inline.dialog != nil {
				t.Fatalf("reply %q, want %q", got, want)
			}
		}
		n := len(h.store.History(1).Messages)
		start()
		clickLabel(t, &router, "Отмена", 0)
		finish("USER_DECLINED")
		start()
		if dir != "" {
			hoverLabel(t, &router, "Выбрать чат")
			settle()
			h.render(filepath.Join(dir, theme+"-prepared-hover.png"), frame)
		}
		clickLabel(t, &router, "Выбрать чат", 0)
		settle()
		pick("Избранное")
		settle()
		if len(result) != 0 || len(h.store.History(1).Messages) != n {
			t.Fatal("sent before confirmation")
		}
		clickLabel(t, &router, "Отправить", 0)
		finish("")
		messages := h.store.History(1).Messages
		if len(messages) != n+1 || messages[n].ViaBotID != bot || messages[n].Kind != model.MessagePhoto {
			t.Fatal("forecast missing from Saved Messages")
		}
		at, ok := h.store.Landmark("via")
		if !ok {
			t.Fatal("missing inline bot message")
		}
		a.OpenMessage(at.ChatID, at.MessageID)
		settle()
		label := "через @demo_bot"
		if dir != "" {
			hoverLabel(t, &router, label)
			settle()
			h.render(filepath.Join(dir, theme+"-via-hover.png"), frame)
		}
		clickLabel(t, &router, label, 0)
		draw()
		c := a.history.composer
		d := c.draft(at.ChatID)
		if a.selected != at.ChatID || d.editor.Text() != "@demo_bot " || d.sending {
			t.Fatalf("via bot opened chat %d with draft %q", a.selected, d.editor.Text())
		}
		waitFor(t, "via bot results", draw, func() bool {
			return c.inlineVisible() && len(c.inline.rows) > 0
		})
		if !router.Source().Focused(&d.editor) {
			t.Fatal("via bot did not focus the composer")
		}
		clickLabel(t, &router, "Отменить запрос боту", 0)
		draw()
		if c.inlineVisible() {
			t.Fatal("results stayed open after cancellation")
		}
		clickLabel(t, &router, label, 0)
		waitFor(t, "reopened via bot results", draw, func() bool {
			return c.inlineVisible() && len(c.inline.rows) > 0
		})
		if dir != "" {
			settle()
			h.render(filepath.Join(dir, theme+"-via-results.png"), frame)
		}
	}
}
