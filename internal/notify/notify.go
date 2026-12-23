// SPDX-License-Identifier: Unlicense OR MIT

// Package notify shows desktop notifications: through the freedesktop
// Notifications service on Linux and FreeBSD, the notify command on Haiku,
// as the tray icon's balloon on Windows, which shows them as toasts, and as
// the browser's own from a page.
package notify

import "unicode/utf8"

// Notification is one notification.
type Notification struct {
	Title, Body string
	Sound       bool
	// Tag names what the notification is about; a new one with the same tag
	// takes the place of the old.
	Tag string
	// Open runs on a goroutine of its own when the notification is clicked,
	// with the activation token the desktop gave, if any.
	Open func(token string)
}

// Balloon is the tray icon, which shows notifications on Windows.
type Balloon interface {
	Notify(title, text string, sound bool) error
}

// Notifier shows notifications. Show never blocks for long and fails
// quietly: a desktop without notifications is not an error to the user.
type Notifier interface {
	Show(Notification)
	// Clicked is for the tray to call when its balloon is clicked.
	Clicked(token string)
	Close()
}

// Permission is whether the client may show notifications. Only a browser
// asks the user; elsewhere it is always Granted.
type Permission uint8

const (
	Granted Permission = iota
	// Askable is before the user was asked, by Ask.
	Askable
	// Denied is the user's or the browser's refusal, which only the
	// browser's settings of the site take back.
	Denied
	// Unsupported is a page the browser shows no notifications of: one
	// without HTTPS, or, on an iPhone, one not on the home screen.
	Unsupported
)

// clip shortens s to n runes, with an ellipsis.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}
