// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js && !android

package notify

// Allowed reports whether the client may show notifications.
func Allowed() Permission { return Granted }

// Ask has the browser, or Android, ask the user; elsewhere there is nothing to ask.
func Ask(done func()) { done() }
