// SPDX-License-Identifier: Unlicense OR MIT

// Package intent opens things in other apps of Android's, by its intents: a
// video in a player, a link in a browser, a file in the app of its kind. It
// also asks for files in the system's dialogs, and puts pictures on the
// clipboard and takes them from it (files_android.go). Elsewhere there is
// nothing of it but the types: programs are started there (pkg/program).
//
// Its Java is compiled into the APK, and android_application.xml put into the
// manifest, by gogio with a patch: docs/BUILD_ANDROID.md, "gogio's patch".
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
	// Read lets that app read the file at URI, an Address of this client.
	Read bool
	// Title names it, and Position is where a player is to start: extras
	// that VLC, mpv and the players after MX Player read.
	Title    string
	Position time.Duration
}
