// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"sync"

	"komarugram/pkg/miniapp"
)

// systemDialogs are the dialogs of the system the client waits for that cover
// all of it: Android's for files, and those of a phone's browser. The client
// goes out of sight then, though the user did not leave it, and does not lock
// (LockHidden). Each is good for one time out of sight: a dialog that never
// tells it was closed, as in some browsers, must not keep the client open.
var systemDialogs = struct {
	sync.Mutex
	last int
	open map[int]bool
}{open: map[int]bool{}}

// openSystemDialog notes a dialog about to be opened; closed is to be called
// once it is answered.
func openSystemDialog() (closed func()) {
	d := &systemDialogs
	d.Lock()
	defer d.Unlock()
	d.last++
	id := d.last
	d.open[id] = true
	return func() {
		d.Lock()
		defer d.Unlock()
		delete(d.open, id)
	}
}

// underSystemDialog reports whether it is such a dialog that took the client
// out of sight.
func underSystemDialog() bool {
	d := &systemDialogs
	d.Lock()
	covered := len(d.open) > 0
	clear(d.open)
	d.Unlock()
	// A page of a Mini App opens one by itself.
	return covered || miniapp.Uploading()
}
