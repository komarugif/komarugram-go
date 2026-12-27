// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"strings"
	"unicode"

	"komarugram/internal/terminal"
)

// editor is a field of text, and the place in it, in bytes.
type editor struct {
	text string
	at   int
}

func (e *editor) insert(s string) {
	s = terminal.Clean(s)
	e.text = e.text[:e.at] + s + e.text[e.at:]
	e.at += len(s)
}

func (e *editor) remove(from, to int) {
	e.text = e.text[:from] + e.text[to:]
	e.at = from
}

// before is the place one character back from the cursor, after the one
// forward.
func (e *editor) before() int {
	last := 0
	for i := 0; i < e.at; i += terminal.First(e.text[i:]) {
		last = i
	}
	return last
}

func (e *editor) after() int { return e.at + terminal.First(e.text[e.at:]) }

// wordBefore is where the word before the cursor starts.
func (e *editor) wordBefore() int {
	head := strings.TrimRightFunc(e.text[:e.at], unicode.IsSpace)
	i := strings.LastIndexFunc(head, unicode.IsSpace)
	if i < 0 {
		return 0
	}
	return i + len(" ")
}

// edit takes a key of writing, and reports whether it was one.
func (e *editor) edit(k terminal.Key) bool {
	switch k.Code {
	case terminal.Char:
		switch {
		case k.Ctrl && k.Rune == 'w':
			e.remove(e.wordBefore(), e.at)
		case k.Ctrl && k.Rune == 'u':
			e.remove(0, e.at)
		case k.Ctrl && k.Rune == 'k':
			e.text = e.text[:e.at]
		case k.Ctrl && k.Rune == 'a':
			e.at = 0
		case k.Ctrl || k.Alt:
			return false
		default:
			e.insert(string(k.Rune))
		}
	case terminal.Paste:
		e.insert(k.Text)
	case terminal.Backspace:
		if k.Alt || k.Ctrl {
			e.remove(e.wordBefore(), e.at)
		} else {
			e.remove(e.before(), e.at)
		}
	case terminal.Delete:
		e.remove(e.at, e.after())
	case terminal.Left:
		e.at = e.before()
	case terminal.Right:
		e.at = e.after()
	case terminal.Home:
		e.at = 0
	case terminal.End:
		e.at = len(e.text)
	default:
		return false
	}
	return true
}

func (e *editor) blank() bool { return strings.TrimSpace(e.text) == "" }

// layout breaks the text into lines of w cells, by characters, so that a
// line does not move as the word after it grows, and tells where the cursor
// is.
func (e *editor) layout(w int) (lines []string, x, y int) {
	w = max(w, 2)
	start, width := 0, 0
	for i := 0; ; {
		if i == e.at {
			x, y = width, len(lines)
		}
		if i >= len(e.text) {
			break
		}
		n := terminal.First(e.text[i:])
		c := e.text[i : i+n]
		if c == "\n" {
			lines = append(lines, e.text[start:i])
			start, width = i+n, 0
		} else {
			cw := terminal.Width(c)
			if width+cw > w {
				lines = append(lines, e.text[start:i])
				start, width = i, 0
				if i == e.at {
					x, y = 0, len(lines)
				}
			}
			width += cw
		}
		i += n
	}
	return append(lines, e.text[start:]), x, y
}
