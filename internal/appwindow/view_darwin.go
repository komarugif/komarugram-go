// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && cgo

package appwindow

import (
	"gioui.org/app"
	"gioui.org/io/event"
)

func viewHandle(e event.Event) (uintptr, bool) {
	view, ok := e.(app.AppKitViewEvent)
	return view.View, ok
}
