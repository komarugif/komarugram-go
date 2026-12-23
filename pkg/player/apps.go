// SPDX-License-Identifier: Unlicense OR MIT

package player

import (
	"errors"
	"strings"
	"time"
)

// On Android the players are apps, not programs: one is handed the address of
// a Stream by an intent and plays on its own, with no channel to drive it
// over, and nobody tells when it is done.

// ErrNoApp is a file no app on the device opens.
var ErrNoApp = errors.New("no app opens this file")

// Media is what a player is told of a file it is handed.
type Media struct {
	// MIME is its type; Audio tells a sound, which the type may not.
	MIME  string
	Audio bool
	// Title is shown in place of the address, and Start is where to start.
	Title string
	Start time.Duration
}

// kind is the type an app is found by: players take any of video and of
// audio, and what a sender called the file may be neither.
func (m Media) kind() string {
	switch {
	case strings.HasPrefix(m.MIME, "video/") || strings.HasPrefix(m.MIME, "audio/"):
		return m.MIME
	case m.Audio:
		return "audio/*"
	}
	return "video/*"
}
