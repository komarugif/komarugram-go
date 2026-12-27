// SPDX-License-Identifier: Unlicense OR MIT

//go:build !android || !cgo

package phone

// Rings reports whether the system rings of a call that comes in.
const Rings = false

// Show tells the system of the call; nil once there is none.
func Show(*Call) error { return nil }

// OnAction sets what is done with the system's buttons.
func OnAction(func(Action)) {}

// HasSpeaker reports whether the sound goes by the ear or loud, as SetSpeaker
// says.
func HasSpeaker() bool { return false }

func SetSpeaker(bool) error { return nil }

func Speaker() bool { return false }

// Watch tells that the user watches the pictures of the call, or no longer
// does: the screen stays on meanwhile, and the sound becomes loud, but with a
// headset. It costs nothing where nothing changed.
func Watch(bool) error { return nil }
