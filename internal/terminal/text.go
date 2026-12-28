// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"strings"
	"unicode"

	"github.com/rivo/uniseg"
)

// tabWidth is how many spaces a tab becomes.
const tabWidth = 4

// Clean is s without what a terminal would act on rather than show: control
// characters, an escape sequence's first of all, and the marks that turn the
// direction of the text after them around. Lines stay; tabs become spaces.
// Whatever others wrote goes through it before it is drawn.
func Clean(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\r' || r == '\u2028' || r == '\u2029':
			return '\n'
		case unicode.IsControl(r) && r != '\t':
			return -1
		case r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069':
			return -1
		case r == graphicRune:
			// The cell of a picture, which a terminal would look for.
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\t", strings.Repeat(" ", tabWidth)))
}

// CleanLine is Clean on one line.
func CleanLine(s string) string {
	return strings.Join(strings.Fields(Clean(s)), " ")
}

// Width is how many cells s takes.
func Width(s string) int { return uniseg.StringWidth(s) }

// Cut is as much of s as fits in w cells, ending with an ellipsis when that
// is not all.
func Cut(s string, w int) string {
	if Width(s) <= w {
		return s
	}
	if w <= 0 {
		return ""
	}
	head, _ := split(s, w-1)
	return head + "…"
}

// split takes the most of s that fits in w cells.
func split(s string, w int) (head, rest string) {
	at, state := 0, -1
	for rest := s; rest != ""; {
		var c string
		var cw int
		c, rest, cw, state = uniseg.FirstGraphemeClusterInString(rest, state)
		if cw > w {
			break
		}
		w -= cw
		at += len(c)
	}
	return s[:at], s[at:]
}

// Wrap breaks s into lines of at most w cells, between words where it can.
// It returns at least one line.
func Wrap(s string, w int) []string {
	var out []string
	for _, row := range WrapAt(s, w) {
		out = append(out, s[row[0]:row[1]])
	}
	return out
}

// WrapAt is Wrap by where each line starts in s and ends.
func WrapAt(s string, w int) (out [][2]int) {
	w = max(w, 2) // A wide character always fits.
	from := 0
	for _, line := range strings.Split(s, "\n") {
		next := from + len(line) + 1
		for Width(line) > w {
			head, rest := split(line, w)
			if i := strings.LastIndexByte(head, ' '); i > 0 && !strings.HasPrefix(rest, " ") && strings.TrimSpace(head[:i]) != "" {
				head, rest = head[:i], line[i:]
			}
			out = append(out, [2]int{from, from + len(strings.TrimRight(head, " "))})
			left := strings.TrimLeft(rest, " ")
			from += len(line) - len(left)
			line = left
		}
		out = append(out, [2]int{from, from + len(line)})
		from = next
	}
	return out
}
