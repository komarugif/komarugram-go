// SPDX-License-Identifier: Unlicense OR MIT

//go:build !android && !windows && !(darwin && !ios && cgo) && !(((linux && !android) || freebsd || openbsd) && !nox11)

package appwindow

import (
	"gioui.org/io/event"
)

// viewHandle tells the window's native handle, which this platform has none
// of to give: the content hosts nothing over its own drawing.
func viewHandle(event.Event) (uintptr, bool) { return 0, false }
