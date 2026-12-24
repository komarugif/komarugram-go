// SPDX-License-Identifier: Unlicense OR MIT

package appwindow

import (
	"gioui.org/app"
	"gioui.org/io/event"
)

// viewHandle tells the view the window draws in, which the pages of Mini Apps
// lie over: another one once Android made the activity again. It holds only
// while the event is handled.
func viewHandle(e event.Event) (uintptr, bool) {
	view, ok := e.(app.AndroidViewEvent)
	return view.View, ok
}
