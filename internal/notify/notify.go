// SPDX-License-Identifier: Unlicense OR MIT

// Package notify shows desktop notifications: through the freedesktop
// Notifications service on Linux and FreeBSD, the notify command on Haiku,
// as the tray icon's balloon on Windows, which shows them as toasts, as the
// browser's own from a page, and through Android's NotificationManager.
package notify

import (
	"image"
	"unicode/utf8"
)

// Notification is one notification.
type Notification struct {
	Title, Body string
	Sound       bool
	// Icon is the optional peer avatar for Windows notifications.
	Icon image.Image
	// Tag names what the notification is about; a new one with the same tag
	// takes the place of the old.
	Tag string
	// Kind names the notifications it is one of, KindName in words: Android's
	// settings have the sound and more for each kind.
	Kind, KindName string
	// Open runs on a goroutine of its own when the notification is clicked,
	// with the activation token the desktop gave, if any. A Shade tells of
	// the click by Opens instead.
	Open func(token string)
}

// Balloon is the tray icon, which shows notifications on Windows.
type Balloon interface {
	Notify(title, text string, sound bool, icon image.Image) error
}

// Notifier shows notifications. Show never blocks for long and fails
// quietly: a desktop without notifications is not an error to the user.
type Notifier interface {
	Show(Notification)
	// Clicked is for the tray to call when its balloon is clicked.
	Clicked(token string)
	Close()
}

// Shade is the notifier of a system that keeps notifications until they are
// touched or swept away, past the process that showed them: Android.
type Shade interface {
	Notifier
	// Opens sets what a touch of the notification tagged tag does, of one
	// from before this process too. It is called at once for the touch that
	// started the process.
	Opens(open func(tag string))
	// Withdraw takes away those that read reports to be out of date.
	Withdraw(read func(tag string) bool)
	// Keep has the system let the process run out of sight, for messages to
	// go on coming, with a standing notification of s; nil no longer. It
	// waits until notifications are allowed, and may be called again and
	// again.
	Keep(s *Standing)
}

// Standing is the notification that stays while a Shade keeps the process.
type Standing struct {
	Title, Text string
	// KindName is what Android's settings call it.
	KindName string
}

// Permission is whether the client may show notifications. Only a browser
// and Android ask the user; elsewhere it is always Granted.
type Permission uint8

const (
	Granted Permission = iota
	// Askable is before the user was asked, by Ask; on Android also after a
	// refusal.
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
