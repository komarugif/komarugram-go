// SPDX-License-Identifier: Unlicense OR MIT

package appwindow

import (
	"sync"
	"syscall/js"

	"gioui.org/app"
	"gioui.org/io/event"
)

// pageView is the element of the page the window's canvas is in.
type pageView struct {
	mu      sync.Mutex
	element js.Value
}

func (p *pageView) take(e event.Event) {
	if view, ok := e.(app.JSViewEvent); ok {
		p.mu.Lock()
		p.element = view.Element
		p.mu.Unlock()
	}
}

// PageElement is the element of the page the window's canvas is in, for what
// the content puts under the canvas; it is falsy once the window is gone.
func (w *Window) PageElement() js.Value {
	w.page.mu.Lock()
	defer w.page.mu.Unlock()
	return w.page.element
}
