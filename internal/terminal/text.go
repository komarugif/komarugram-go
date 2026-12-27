// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/width"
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
		}
		return r
	}, strings.ReplaceAll(s, "\t", strings.Repeat(" ", tabWidth)))
}

// CleanLine is Clean on one line.
func CleanLine(s string) string {
	return strings.Join(strings.Fields(Clean(s)), " ")
}

// runeWidth is how many cells r takes.
func runeWidth(r rune) int {
	switch {
	case r < 0x20 || r >= 0x7f && r < 0xa0:
		return 0
	case r < 0x300:
		return 1
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	case r >= 0x1160 && r <= 0x11ff: // The vowels and tails of Hangul syllables.
		return 0
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

const joiner = '\u200d'

func regional(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }
func skinTone(r rune) bool { return r >= 0x1f3fb && r <= 0x1f3ff }

// cluster is the length in bytes and the width in cells of the first thing
// of s drawn as one: a character with its marks, an emoji joined of several,
// a flag.
func cluster(s string) (n, w int) {
	first, n := utf8.DecodeRuneInString(s)
	if first == '\n' {
		return n, 0
	}
	w = runeWidth(first)
	last, flag := first, regional(first)
	for n < len(s) {
		r, size := utf8.DecodeRuneInString(s[n:])
		switch {
		case r == '\n':
			return n, w
		case last == joiner && w > 0, skinTone(r) && w == 2:
			// Part of the emoji before it.
		case flag && regional(r):
			flag, w = false, 2
		case runeWidth(r) == 0:
		default:
			return n, w
		}
		last = r
		n += size
	}
	return n, w
}

// Width is how many cells s takes.
func Width(s string) int {
	total := 0
	for len(s) > 0 {
		n, w := cluster(s)
		total += w
		s = s[n:]
	}
	return total
}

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
	i := 0
	for i < len(s) {
		n, cw := cluster(s[i:])
		if cw > w {
			break
		}
		w -= cw
		i += n
	}
	return s[:i], s[i:]
}

// Wrap breaks s into lines of at most w cells, between words where it can.
// It returns at least one line.
func Wrap(s string, w int) []string {
	w = max(w, 2) // A wide character always fits.
	var out []string
	for _, line := range strings.Split(s, "\n") {
		for Width(line) > w {
			head, rest := split(line, w)
			if i := strings.LastIndexByte(head, ' '); i > 0 && !strings.HasPrefix(rest, " ") && strings.TrimSpace(head[:i]) != "" {
				head, rest = head[:i], line[i:]
			}
			out = append(out, strings.TrimRight(head, " "))
			line = strings.TrimLeft(rest, " ")
		}
		out = append(out, line)
	}
	return out
}

// First is the length in bytes of the first character of s, with the marks
// and the emoji drawn as one with it; 0 for an empty s.
func First(s string) int {
	if s == "" {
		return 0
	}
	n, _ := cluster(s)
	return n
}
