// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/rivo/uniseg"

	"komarugram/internal/terminal"
)

func init() {
	// The widgets are in the terminal's own colors, whatever its theme is,
	// not on tview's black.
	tview.Styles = tview.Theme{}
}

// The styles of the client: the terminal's own colors and attributes, so
// that a terminal without colors shows what matters too.
var (
	plain   = tcell.StyleDefault
	bold    = plain.Bold(true)
	dim     = plain.Dim(true)
	inverse = plain.Reverse(true)
	accent  = plain.Foreground(tcell.ColorTeal)
	link    = plain.Foreground(tcell.ColorNavy)
	warning = plain.Foreground(tcell.ColorOlive)
	failure = plain.Foreground(tcell.ColorMaroon)
	// cover is what spoilers are filled with, a gray seen on black and on
	// white. Dim is not it: Konsole shows it as bright as the text. Bold tells
	// it from a cell of a picture, for the dust to find it.
	cover = plain.Foreground(coverColor).Bold(true)
)

var coverColor = tcell.NewHexColor(0x767676)

// coverTag is cover as a tag of tview's.
const coverTag = "[#767676::b]"

// nameColors are the colors of the names in a chat.
var nameColors = []tcell.Color{tcell.ColorMaroon, tcell.ColorGreen, tcell.ColorOlive, tcell.ColorNavy, tcell.ColorPurple, tcell.ColorTeal}

// span is text of one style, and line a line of them. The text is
// terminal.Clean, and has no tags: brackets in it are brackets.
type span struct {
	text  string
	style tcell.Style
}

type line []span

func styled(s string, style tcell.Style) line { return line{{s, style}} }

func (l line) width() int {
	w := 0
	for _, s := range l {
		w += terminal.Width(s.text)
	}
	return w
}

// put draws l at x, y in w cells, cut to them, and fills the rest of them.
func put(screen tcell.Screen, x, y, w int, l line, fill tcell.Style) {
	for _, s := range l {
		if w <= 0 {
			return
		}
		state := -1
		for rest := terminal.Cut(s.text, w); rest != ""; {
			var c string
			var cw int
			c, rest, cw, state = uniseg.FirstGraphemeClusterInString(rest, state)
			if cw == 0 {
				continue
			}
			runes := []rune(c)
			screen.SetContent(x, y, runes[0], runes[1:], s.style)
			x, w = x+cw, w-cw
		}
	}
	for ; w > 0; w-- {
		screen.SetContent(x, y, ' ', nil, fill)
		x++
	}
}

func repeat(s string, n int) string { return strings.Repeat(s, max(n, 0)) }

// bar is rows of text that are made anew for each frame.
type bar struct {
	*tview.Box
	rows func(w int) []line
	fill tcell.Style
}

func newBar(fill tcell.Style, rows func(w int) []line) *bar {
	return &bar{Box: tview.NewBox(), rows: rows, fill: fill}
}

func (b *bar) Draw(screen tcell.Screen) {
	x, y, w, h := b.GetRect()
	if w <= 0 || h <= 0 {
		return
	}
	rows := b.rows(w)
	for i := range h {
		var l line
		if i < len(rows) {
			l = rows[i]
		}
		put(screen, x, y+i, w, l, b.fill)
	}
}
