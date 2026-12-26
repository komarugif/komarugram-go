// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"image"
	"image/color"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"komarugram/internal/messenger/model"
)

// fakeView is a page in the client's window, drawn at once.
type fakeView struct{ done chan struct{} }

func (fakeView) SetBounds(image.Rectangle) {}
func (fakeView) SetCorner(int)             {}
func (fakeView) SetBackground(color.NRGBA) {}
func (fakeView) SetVisible(bool)           {}
func (fakeView) Ready() bool               { return true }
func (v fakeView) Done() <-chan struct{}   { return v.done }

// An app whose page lies in the client's window has its buttons drawn there,
// not in the page, and is told of the window.
func TestShownApp(t *testing.T) {
	h := newHarness(t)
	h.r.view = func(App, func()) PageView { return fakeView{done: make(chan struct{})} }
	var shown atomic.Pointer[Shown]
	var changes atomic.Int32
	h.r.hooks.Show = func(s *Shown) func() {
		shown.Store(s)
		return func() { changes.Add(1) }
	}
	h.theme = `{"bg_color":"#112244"}`
	h.launch(model.WebViewSimple)
	h.wait("the app is shown", func() bool { return shown.Load() != nil })
	s := shown.Load()

	h.app.emit("web_app_setup_main_button", `{"is_visible":true,"is_active":false,"text":"Buy","color":"#112233","text_color":"#ffffff"}`)
	h.app.emit("web_app_setup_back_button", `{"is_visible":true}`)
	h.wait("the buttons", func() bool { return s.Buttons().Main.Visible && s.Back() })
	if want := (Button{Visible: true, Text: "Buy", Color: "#112233", TextColor: "#ffffff"}); s.Buttons().Main != want {
		t.Errorf("the main button is %+v, want %+v", s.Buttons().Main, want)
	}
	h.app.emit("web_app_setup_secondary_button", `{"is_visible":true,"text":" Later ","position":"top"}`)
	h.app.emit("web_app_set_header_color", `{"color_key":"bg_color"}`)
	h.app.emit("web_app_set_background_color", `{"color":"#ABCDEF"}`)
	h.app.emit("web_app_request_fullscreen", "")
	h.wait("the rest of its look", func() bool { return s.Fullscreen() })
	if want := (Button{Visible: true, Active: true, Text: "Later", Position: "top"}); s.Buttons().Secondary != want {
		t.Errorf("the secondary button is %+v, want %+v", s.Buttons().Secondary, want)
	}
	if want := (Colors{Header: "#112244", Background: "#ABCDEF"}); s.Colors() != want {
		t.Errorf("the colors are %+v, want %+v", s.Colors(), want)
	}
	if changes.Load() < 2 {
		t.Error("the window is not told of the buttons")
	}
	if _, evals, _ := h.app.got(); slices.ContainsFunc(evals, func(js string) bool { return strings.Contains(js, "Buy") }) {
		t.Errorf("the button is drawn in the page too: %q", evals)
	}

	s.PressMain()
	s.PressBack()
	s.SetHeight(512)
	s.SetTheme(`{"bg_color":"#000000"}`)
	h.wait("the app is told", func() bool {
		sends, _, _ := h.app.got()
		all := strings.Join(sends, "\n")
		return strings.Contains(all, "main_button_pressed") && strings.Contains(all, "back_button_pressed") &&
			strings.Contains(all, `"height":512`) && strings.Contains(all, `{"theme_params":{"bg_color":"#000000"}}`) &&
			strings.Contains(all, `fullscreen_changed {"is_fullscreen":true}`)
	})
	if got := s.Colors().Header; got != "#000000" {
		t.Errorf("the title is %s, and does not follow the theme", got)
	}
	s.Close()
	if _, _, closed := h.app.got(); !closed {
		t.Error("the window closed, and the app runs on")
	}
}
