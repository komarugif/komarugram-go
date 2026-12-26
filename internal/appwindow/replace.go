// SPDX-License-Identifier: Unlicense OR MIT

package appwindow

import (
	"sync"

	"gioui.org/app"
	"gioui.org/io/system"
)

// Where the application has one window (a phone, a browser's page), one
// content takes the place of another in it: the account switched to, or a
// sign-in. Each content still has a Window of its own, so that what the
// content before it left running, and what is keyed by its Window, never
// reaches the one after; both draw in the same window of the system.

// turn is the place of a Window among those that take turns in one window of
// the system.
type turn struct {
	mu sync.Mutex
	// waiting are the contents to come after this one, and next the Window
	// that came.
	waiting []Spec
	next    *Window
}

// Replace shows spec in w in place of what w shows, which is closed first,
// as when its window closes. Several wait for their turn. It may be called
// from any goroutine, and with a Window that was replaced itself.
func (h *Host) Replace(w *Window, spec Spec) {
	w.turn.mu.Lock()
	next := w.turn.next
	if next == nil {
		w.turn.waiting = append(w.turn.waiting, spec)
	}
	w.turn.mu.Unlock()
	if next != nil {
		h.Replace(next, spec)
		return
	}
	// The loop looks at what waits after an event: past w.Invalidate, which
	// a suspended window ignores.
	if w.Window != nil {
		w.Window.Invalidate()
	}
}

// Replaced reports whether another content took the place of w's, or is
// about to: w closes, and the window of the system stays.
func (w *Window) Replaced() bool {
	w.turn.mu.Lock()
	defer w.turn.mu.Unlock()
	return w.turn.next != nil || len(w.turn.waiting) > 0
}

// replacement is the Window that took the place of w, nil while w has it.
func (w *Window) replacement() *Window {
	w.turn.mu.Lock()
	defer w.turn.mu.Unlock()
	return w.turn.next
}

// succeed gives the window of the system to the first of the contents that
// wait, and returns its Window: it starts with what the system told w of the
// window, which it does not tell again.
func (h *Host) succeed(w *Window) (*Window, Spec) {
	n := &Window{
		Window: w.Window, host: h, Page: w.Page,
		titleDirty: true,
		taken:      true, focused: w.focused, minimized: w.minimized, fullscreen: w.fullscreen,
		transparent: w.transparent, blurred: w.blurred,
		blurAsked: w.blurAsked, transparentAsked: w.transparentAsked, blurWanted: w.blurWanted, ownFrame: w.ownFrame,
		frameDark: w.frameDark, frameDarkSet: w.frameDarkSet, frameColor: w.frameColor, barsColor: w.barsColor,
		view: w.view, captureApplied: w.captureApplied, captureExcluded: w.captureExcluded,
	}
	n.frame.shown, n.frame.maximized = w.frame.shown, w.frame.maximized
	n.suspended.Store(w.suspended.Load())
	w.turn.mu.Lock()
	spec := w.turn.waiting[0]
	n.title = spec.Options.Title
	n.turn.waiting = w.turn.waiting[1:]
	w.turn.waiting, w.turn.next = nil, n
	w.turn.mu.Unlock()

	h.mu.Lock()
	delete(h.windows, w)
	h.windows[n] = struct{}{}
	if _, hidden := h.hidden[w]; hidden {
		delete(h.hidden, w)
		h.hidden[n] = struct{}{}
	}
	if h.main == w {
		h.main = n
	}
	h.mu.Unlock()
	return n, spec
}

// Perform asks the system for actions on the window. Of a content over
// another window it closes or raises that content; one that was replaced has
// no window left to act on.
func (w *Window) Perform(actions system.Action) {
	switch {
	case w.layer != nil:
		w.layer.perform(actions)
	case w.replacement() != nil:
	default:
		w.Window.Perform(actions)
	}
}

// Option changes the window. Of a content over another window it changes the
// size, which is all it has of its own.
func (w *Window) Option(opts ...app.Option) {
	switch {
	case w.layer != nil:
		w.layer.option(opts)
	case w.replacement() != nil:
	default:
		w.Window.Option(opts...)
	}
}

// Activate raises the window, with the XDG activation token if there is one;
// see [app.Window.Activate].
func (w *Window) Activate(token string) {
	switch next := w.replacement(); {
	case w.layer != nil:
		w.layer.perform(system.ActionRaise)
	case next != nil:
		next.Activate(token)
	default:
		w.Window.Activate(token)
	}
}
