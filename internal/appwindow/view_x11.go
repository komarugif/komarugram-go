// SPDX-License-Identifier: Unlicense OR MIT

//go:build ((linux && !android) || freebsd || openbsd) && !nox11

package appwindow

import (
	"gioui.org/app"
	"gioui.org/io/event"
)

// viewHandle tells the window's native handle, for what the content hosts
// over its own drawing: a web view of the news feed, placed in the client
// area of the window. The handle of an X11 window is what the browser's
// window is reparented into, the way the WebView of Windows is bound to the
// window's HWND.
func viewHandle(e event.Event) (uintptr, bool) {
	view, ok := e.(app.X11ViewEvent)
	return view.Window, ok
}
