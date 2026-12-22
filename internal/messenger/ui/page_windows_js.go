// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"syscall/js"

	"gio-mw/wdk"
)

// Only the main UI publishes preferences. Child windows have their own
// motion settings and some, like the media viewer, always draw in dark.
type pageWindows struct {
	ready, dark, animate bool
}

func (a *App) syncPageWindows(dark bool) {
	animate := a.window.Motion.AnimationEnabled(wdk.AnimationDialog)
	next := pageWindows{ready: true, dark: dark, animate: animate}
	if next == a.pageWindows {
		return
	}
	a.pageWindows = next
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		return
	}
	root := doc.Call("getElementById", "giowindow")
	if root.Truthy() && root.Get("gioPreferences").Type() == js.TypeFunction {
		root.Call("gioPreferences", dark, animate)
	}
}
