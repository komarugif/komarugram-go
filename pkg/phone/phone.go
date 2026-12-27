// SPDX-License-Identifier: Unlicense OR MIT

// Package phone makes a call one of the system's own where that is a phone's:
// on Android it rings as the user set it to, shows over a locked screen, goes
// on out of sight, and sounds by the ear or loud. Elsewhere it does nothing.
package phone

// State is how far the call is, for the system.
type State int

const (
	// Incoming is one to answer.
	Incoming State = iota + 1
	// Calling is one on its way, and Talking one with sound.
	Calling
	Talking
)

// Call is what the system shows of a call.
type Call struct {
	State State
	Name  string
	// Status is how it stands, and the others are the texts of the buttons
	// and the name of the kind of notifications.
	Status, Answer, Decline, End, Kind string
}

// Action is what the user did outside the client's window.
type Action int

const (
	Answer Action = iota + 1
	HangUp
)
