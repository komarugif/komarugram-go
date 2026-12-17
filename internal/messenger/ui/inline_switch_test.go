// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"gioui.org/io/input"
	"gioui.org/io/semantic"
	"gioui.org/layout"

	"komarugram/internal/messenger/miniapps"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

func TestInlineSwitchAndShare(t *testing.T) {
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
		frame := func(gtx layout.Context) {
			gtx.Source = router.Source()
			a.window.Motion.Frame(gtx)
			a.Update(gtx)
			a.Layout(gtx)
			router.Frame(gtx.Ops)
		}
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
	}
}
