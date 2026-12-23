// SPDX-License-Identifier: Unlicense OR MIT

// Package intent opens things in other apps of Android's, by its intents: a
// video in a player, a link in a browser. Elsewhere there is nothing of it
// but the types: programs are started there (pkg/program).
package intent

import (
	"errors"
	"time"
)

// ErrNoApp is an intent no app on the device takes.
var ErrNoApp = errors.New("intent: no app opens this")

// View asks an app to show what is at URI (android.intent.action.VIEW).
type View struct {
	URI string
	// Type is the MIME type of what is there, "" for a link.
	Type string
	// Package is the app to open it, "" for the one the user picks, whom
	// Android asks, or has picked for good; Class is its activity, "" for
	// the one that takes such an intent.
	Package, Class string
	// Title names it, and Position is where a player is to start: extras
	// that VLC, mpv and the players after MX Player read.
	Title    string
	Position time.Duration
}
