// SPDX-License-Identifier: Unlicense OR MIT

package appearance

import "gioui.org/app"

// startPlatform follows the dark theme of the activity, which is known once
// the first window has a view, before its first frame.
func startPlatform(m *Monitor) func() {
	current := func() Scheme {
		night, known := app.NightMode()
		switch {
		case !known:
			return Unknown
		case night:
			return Dark
		}
		return Light
	}
	stop := app.WatchNightMode(func() { m.set(current()) })
	m.mu.Lock()
	m.scheme = current()
	m.mu.Unlock()
	return stop
}
