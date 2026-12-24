// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"fmt"
	"image"
	"image/color"
	"sync"

	"komarugram/internal/crash"
	"komarugram/pkg/miniapp"
)

// Shown is an app, or a site, whose page lies in the client's own window, as
// on Android: the client tells the page its place, and draws the title and
// the app's buttons around it. Where the page has a window of the browser's,
// the buttons are drawn in the page, and there is no Shown.
type Shown struct {
	// Title is the app's, or the site's host.
	Title string
	// View places the page.
	View PageView

	run *run

	mu      sync.Mutex
	changed func()
	buttons Buttons
	colors  Colors
	full    bool
	back    bool
	// height is that of the page in its own pixels, and theme the colors of
	// the window; toldHeight and toldTheme are what the page was told.
	height, toldHeight int
	theme, toldTheme   string
}

// PageView is a page over the client's window: a *miniapp.Embed.
type PageView interface {
	SetBounds(image.Rectangle)
	SetCorner(radius int)
	SetBackground(color.NRGBA)
	SetVisible(on bool)
	Ready() bool
	Done() <-chan struct{}
}

// pageView is the page of app as the client's window has it, nil where the
// page has a window of its own.
func pageView(app App, changed func()) PageView {
	hosted, ok := app.(interface {
		View(changed func(miniapp.EmbedState)) *miniapp.Embed
	})
	if !ok {
		return nil
	}
	if view := hosted.View(func(miniapp.EmbedState) { changed() }); view != nil {
		return view
	}
	return nil
}

// show has the messenger show the page of a, if that is the client's to do.
func (a *run) show(title string) {
	if a.r.hooks.Show == nil {
		return
	}
	s := &Shown{Title: title, run: a, theme: a.theme, toldTheme: a.theme}
	view := a.r.view(a.app, s.redraw)
	if view == nil {
		return
	}
	s.View = view
	a.shown = s
	changed := a.r.hooks.Show(s)
	s.mu.Lock()
	s.changed = changed
	s.mu.Unlock()
}

func (s *Shown) redraw() {
	s.mu.Lock()
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
}

// Buttons are the app's under its page, Back is whether it asks for a back
// button, and Fullscreen for the whole screen.
func (s *Shown) Buttons() Buttons {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buttons
}

// Colors are what the app asked for, "#rrggbb" or "".
func (s *Shown) Colors() Colors {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.colors.in(s.theme)
}

func (s *Shown) Fullscreen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.full
}

// setFullscreen reports whether it was otherwise.
func (s *Shown) setFullscreen(on bool) bool {
	s.mu.Lock()
	was := s.full
	s.full = on
	s.mu.Unlock()
	s.redraw()
	return was != on
}

func (s *Shown) Back() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.back
}

// PressMain and the like tell the app that its button was pressed. They do
// not wait for the page.
func (s *Shown) PressMain()      { s.press("main_button_pressed") }
func (s *Shown) PressSecondary() { s.press("secondary_button_pressed") }
func (s *Shown) PressBack()      { s.press("back_button_pressed") }

// ShownForTest is an app with no page behind it, with what it asked for.
func ShownForTest(title string, view PageView, buttons Buttons, colors Colors, back bool) *Shown {
	return &Shown{Title: title, View: view, buttons: buttons, colors: colors, back: back}
}

func (s *Shown) press(event string) {
	if s.run == nil {
		return
	}
	go func() {
		defer crash.Recover("mini app button", nil)
		s.run.send(event, "null")
	}()
}

// SetHeight tells the height of the page, in its own pixels, and SetTheme the
// colors of the window, for the app to follow.
func (s *Shown) SetHeight(height int) {
	s.mu.Lock()
	s.height = height
	s.mu.Unlock()
}

func (s *Shown) SetTheme(theme string) {
	s.mu.Lock()
	s.theme = theme
	s.mu.Unlock()
}

// Close closes the app. It does not wait for it.
func (s *Shown) Close() {
	if s.run != nil {
		s.run.app.Close()
	}
}

// Closed is closed once the page is gone.
func (s *Shown) Closed() <-chan struct{} { return s.View.Done() }

func viewport(height int) string {
	return fmt.Sprintf(`{"height":%d,"is_state_stable":true,"is_expanded":true}`, height)
}

// tellShown tells the app what changed of the window since it was told.
func (a *run) tellShown() {
	s := a.shown
	if s == nil || !s.View.Ready() {
		return
	}
	s.mu.Lock()
	height, theme := 0, ""
	if s.height > 0 && s.height != s.toldHeight {
		height, s.toldHeight = s.height, s.height
	}
	if s.theme != s.toldTheme {
		theme, s.toldTheme = s.theme, s.theme
	}
	s.mu.Unlock()
	if theme != "" {
		a.theme = theme
		a.send("theme_changed", `{"theme_params":`+theme+`}`)
	}
	if height != 0 {
		a.send("viewport_changed", viewport(height))
	}
}

// pageHeight is the height an app that asks for it is told.
func (a *run) pageHeight() int {
	if s := a.shown; s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.height > 0 {
			return s.height
		}
	}
	return 720
}
