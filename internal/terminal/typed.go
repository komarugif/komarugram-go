// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"time"

	"github.com/gdamore/tcell/v2"
)

// A file dropped on a terminal comes as its path: pasted, as from Konsole, or as
// if it were typed, as from Windows' console, of whose pastes tcell tells
// nothing. What tells it from typing is that it comes at once: nobody has a
// second key down in typedSoon, and once there are two, a busy machine is given
// typedNext for each one more.
const (
	typedSoon = 10 * time.Millisecond
	typedNext = 50 * time.Millisecond
	// typedLeast is the fewest characters that are taken for a paste.
	typedLeast = 4
)

// beginsPath reports whether a path dropped on a terminal of system may begin
// with e: with its root or its drive, or in quotes.
func beginsPath(e *tcell.EventKey, system string) bool {
	if e.Key() != tcell.KeyRune || e.Modifiers()&^tcell.ModShift != 0 {
		return false
	}
	switch r := e.Rune(); r {
	case '/', '\'', '"':
		return true
	default:
		return system == "windows" && (r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z')
	}
}

// typedPath is the event first is given on as: itself, or the start of a paste
// of it and the characters that came with it, which wait in ahead.
func (s *Screen) typedPath(first *tcell.EventKey) tcell.Event {
	typed := []tcell.Event{first}
	for wait := typedSoon; s.pending(wait); wait = typedNext {
		e := s.Screen.PollEvent()
		if k, ok := e.(*tcell.EventKey); ok && k.Key() == tcell.KeyRune && k.Modifiers()&^tcell.ModShift == 0 {
			typed = append(typed, k)
			continue
		}
		if f, ok := e.(*tcell.EventFocus); ok {
			// The terminal gets the keyboard as something is dropped on it.
			s.focused(f.Focused)
			continue
		}
		s.after = e
		break
	}
	if len(typed) >= typedLeast {
		typed = append(append([]tcell.Event{tcell.NewEventPaste(true)}, typed...), tcell.NewEventPaste(false))
	}
	s.ahead = typed[1:]
	return typed[0]
}

// pending waits for an event, and reports whether one came.
func (s *Screen) pending(wait time.Duration) bool {
	for end := time.Now().Add(wait); !s.Screen.HasPendingEvent(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}
