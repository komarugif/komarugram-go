// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"image"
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
	h.launch(model.WebViewSimple)
	h.wait("the app is shown", func() bool { return shown.Load() != nil })
	s := shown.Load()

	h.app.emit("web_app_setup_main_button", `{"is_visible":true,"is_active":false,"text":"Buy","color":"#112233","text_color":"#ffffff"}`)
	h.app.emit("web_app_setup_back_button", `{"is_visible":true}`)
	h.wait("the buttons", func() bool { return s.Main().Visible && s.Back() })
	if want := (MainButton{Visible: true, Text: "Buy", Color: "#112233", TextColor: "#ffffff"}); s.Main() != want {
		t.Errorf("the main button is %+v, want %+v", s.Main(), want)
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
	s.SetTheme(`{"bg_color":"#000"}`)
	h.wait("the app is told", func() bool {
		sends, _, _ := h.app.got()
		all := strings.Join(sends, "\n")
		return strings.Contains(all, "main_button_pressed") && strings.Contains(all, "back_button_pressed") &&
			strings.Contains(all, `"height":512`) && strings.Contains(all, `{"theme_params":{"bg_color":"#000"}}`)
	})
	s.Close()
	if _, _, closed := h.app.got(); !closed {
		t.Error("the window closed, and the app runs on")
	}
}
