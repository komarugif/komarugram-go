// SPDX-License-Identifier: Unlicense OR MIT

package shortcuts

// Key is the unshifted US position of a key on the keyboard, by the name Gio
// gives it (gioui.org/io/key.Name). The settings keep it, and are read by a
// client built without Gio too.
type Key string

// The keys that have no character of their own.
const (
	LeftArrow      Key = "←"
	RightArrow     Key = "→"
	UpArrow        Key = "↑"
	DownArrow      Key = "↓"
	Return         Key = "⏎"
	Enter          Key = "⌤"
	Escape         Key = "⎋"
	Home           Key = "⇱"
	End            Key = "⇲"
	DeleteBackward Key = "⌫"
	DeleteForward  Key = "⌦"
	PageUp         Key = "⇞"
	PageDown       Key = "⇟"
	Tab            Key = "Tab"
	Space          Key = "Space"
)

// Modifiers are the keys held with one, by the bits Gio gives them
// (gioui.org/io/key.Modifiers), which the settings keep.
type Modifiers uint32

const (
	ModCtrl Modifiers = 1 << iota
	ModCommand
	ModShift
	ModAlt
	ModSuper
)

// Contain reports whether m has all of m2.
func (m Modifiers) Contain(m2 Modifiers) bool { return m&m2 == m2 }
