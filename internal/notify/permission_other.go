// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package notify

// Allowed reports whether the client may show notifications.
func Allowed() Permission { return Granted }

// Ask has the browser ask the user; elsewhere there is nothing to ask.
func Ask(done func()) { done() }
