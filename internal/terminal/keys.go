// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Code is which key a Key is.
type Code uint8

const (
	// Char is a character: Key.Rune.
	Char Code = iota
	Enter
	Tab
	BackTab
	Backspace
	Escape
	Up
	Down
	Left
	Right
	Home
	End
	PageUp
	PageDown
	Insert
	Delete
	// Function is a function key, its number in Key.Rune.
	Function
	// Paste is a text pasted: Key.Text.
	Paste
	// FocusIn and FocusOut tell whether the terminal has the keyboard.
	FocusIn
	FocusOut
)

// Key is a key pressed, or what else the terminal tells on its input.
type Key struct {
	Code             Code
	Rune             rune
	Text             string
	Ctrl, Alt, Shift bool
}

// Decoder makes keys of a terminal's input. The zero value is ready.
type Decoder struct {
	buf []byte
	// pasting is set between the marks of a paste.
	pasting bool
}

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

// maxSequence is the longest sequence waited for: what is longer is not one.
const maxSequence = 64

// Waiting reports whether what was fed may be the start of a sequence: a
// lone Escape is a key only when nothing follows it for a while.
func (d *Decoder) Waiting() bool { return len(d.buf) > 0 && !d.pasting }

// Feed takes input and returns the keys it completes.
func (d *Decoder) Feed(b []byte) []Key {
	d.buf = append(d.buf, b...)
	return d.decode(false)
}

// Flush returns the keys of what waits for more input that did not come.
func (d *Decoder) Flush() []Key {
	if d.pasting {
		return nil
	}
	return d.decode(true)
}

func (d *Decoder) decode(flush bool) []Key {
	var out []Key
	for len(d.buf) > 0 {
		if d.pasting {
			i := bytes.Index(d.buf, []byte(pasteEnd))
			if i < 0 {
				return out
			}
			text := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(d.buf[:i]))
			d.buf, d.pasting = d.buf[i+len(pasteEnd):], false
			out = append(out, Key{Code: Paste, Text: strings.ToValidUTF8(text, "�")})
			continue
		}
		k, n, ok := next(d.buf, flush)
		if n == 0 {
			break
		}
		if string(d.buf[:n]) == pasteStart {
			d.pasting = true
		}
		d.buf = d.buf[n:]
		if ok {
			out = append(out, k)
		}
	}
	if len(d.buf) == 0 {
		d.buf = nil
	}
	return out
}

// next is the first key of b and its length; ok is false for a sequence that
// is no key, and n is 0 when b may go on. With flush nothing more comes.
func next(b []byte, flush bool) (k Key, n int, ok bool) {
	switch c := b[0]; {
	case c == 0x1b:
		return escape(b, flush)
	case c == '\r':
		return Key{Code: Enter}, 1, true
	case c == '\t':
		return Key{Code: Tab}, 1, true
	case c == 0x7f || c == 0x08:
		return Key{Code: Backspace}, 1, true
	case c == 0:
		return Key{Rune: ' ', Ctrl: true}, 1, true
	case c < 0x20:
		// Ctrl+A is 1; Ctrl+J is a line feed.
		return Key{Rune: rune(c) + '`', Ctrl: true}, 1, true
	}
	if !utf8.FullRune(b) && !flush {
		return Key{}, 0, false
	}
	r, size := utf8.DecodeRune(b)
	if r == utf8.RuneError && size <= 1 || r >= 0x80 && r < 0xa0 {
		return Key{}, size, false
	}
	return Key{Rune: r}, size, true
}

func escape(b []byte, flush bool) (Key, int, bool) {
	if len(b) == 1 {
		if flush {
			return Key{Code: Escape}, 1, true
		}
		return Key{}, 0, false
	}
	switch b[1] {
	case 0x1b:
		return Key{Code: Escape}, 1, true
	case '[':
		for i := 2; i < len(b) && i < maxSequence; i++ {
			if b[i] >= 0x40 && b[i] <= 0x7e {
				k, ok := control(string(b[2:i]), b[i])
				return k, i + 1, ok
			}
		}
		if flush && len(b) == 2 {
			return Key{Rune: '[', Alt: true}, 2, true
		}
		if flush || len(b) >= maxSequence {
			return Key{}, min(len(b), maxSequence), false
		}
		return Key{}, 0, false
	case 'O':
		if len(b) == 2 {
			if flush {
				return Key{Rune: 'O', Alt: true}, 2, true
			}
			return Key{}, 0, false
		}
		k, ok := control("", b[2])
		return k, 3, ok
	}
	k, n, ok := next(b[1:], flush)
	if n == 0 {
		return Key{}, 0, false
	}
	k.Alt = true
	return k, n + 1, ok
}

// letters are the keys whose sequence ends with a letter.
var letters = map[byte]Key{
	'A': {Code: Up}, 'B': {Code: Down}, 'C': {Code: Right}, 'D': {Code: Left},
	'H': {Code: Home}, 'F': {Code: End}, 'Z': {Code: BackTab},
	'P': {Code: Function, Rune: 1}, 'Q': {Code: Function, Rune: 2},
	'R': {Code: Function, Rune: 3}, 'S': {Code: Function, Rune: 4},
	'M': {Code: Enter}, 'I': {Code: FocusIn}, 'O': {Code: FocusOut},
}

// numbers are the keys whose sequence is a number and a tilde.
var numbers = map[int]Key{
	1: {Code: Home}, 2: {Code: Insert}, 3: {Code: Delete}, 4: {Code: End},
	5: {Code: PageUp}, 6: {Code: PageDown}, 7: {Code: Home}, 8: {Code: End},
	11: {Code: Function, Rune: 1}, 12: {Code: Function, Rune: 2}, 13: {Code: Function, Rune: 3},
	14: {Code: Function, Rune: 4}, 15: {Code: Function, Rune: 5}, 17: {Code: Function, Rune: 6},
	18: {Code: Function, Rune: 7}, 19: {Code: Function, Rune: 8}, 20: {Code: Function, Rune: 9},
	21: {Code: Function, Rune: 10}, 23: {Code: Function, Rune: 11}, 24: {Code: Function, Rune: 12},
}

// control is the key of the sequence of params that ends with final.
func control(params string, final byte) (Key, bool) {
	fields := strings.Split(params, ";")
	number := func(i int) int {
		if i >= len(fields) {
			return 0
		}
		n, err := strconv.Atoi(fields[i])
		if err != nil {
			return 0
		}
		return n
	}
	k, ok := letters[final]
	if final == '~' {
		k, ok = numbers[number(0)]
	}
	if !ok {
		return Key{}, false
	}
	if m := number(1) - 1; m > 0 {
		k.Shift, k.Alt, k.Ctrl = m&1 != 0, m&2 != 0, m&4 != 0
	}
	return k, true
}
