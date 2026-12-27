// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"fmt"
	"io"
	"strings"
)

// Color is one of the terminal's own sixteen colors, which its theme sets;
// 0 is the color of plain text.
type Color uint8

const (
	Default Color = iota
	Red
	Green
	Yellow
	Blue
	Magenta
	Cyan
)

// Style is how text is drawn.
type Style struct {
	Color                    Color
	Bold, Dim, Reverse, Ital bool
}

func (s Style) sequence() string {
	var b strings.Builder
	b.WriteString("\x1b[0")
	for _, a := range [...]struct {
		on   bool
		code string
	}{{s.Bold, ";1"}, {s.Dim, ";2"}, {s.Ital, ";3"}, {s.Reverse, ";7"}} {
		if a.on {
			b.WriteString(a.code)
		}
	}
	if s.Color != Default {
		fmt.Fprintf(&b, ";%d", 30+s.Color)
	}
	b.WriteByte('m')
	return b.String()
}

// Span is text of one style.
type Span struct {
	Text  string
	Style Style
}

// Line is a line of text. Its texts are Clean.
type Line []Span

// Text is a line of one style.
func Text(s string, style Style) Line { return Line{{Text: s, Style: style}} }

// Width is how many cells l takes.
func (l Line) Width() int {
	w := 0
	for _, s := range l {
		w += Width(s.Text)
	}
	return w
}

// piece is a line drawn from a column, in a width.
type piece struct {
	x, w int
	line Line
	fill Style
}

// Frame is what the screen shows next.
type Frame struct {
	W, H int
	rows [][]piece
	// CursorX and CursorY are where the cursor is, shown when Cursor is
	// set.
	Cursor           bool
	CursorX, CursorY int
}

// NewFrame is an empty frame of w by h cells.
func NewFrame(w, h int) *Frame { return &Frame{W: w, H: h, rows: make([][]piece, max(h, 0))} }

// Put draws line on row y from column x, cut to w cells and filled to them
// with fill. Pieces of a row do not overlap, and come from left to right.
func (f *Frame) Put(x, y, w int, line Line, fill Style) {
	w = min(w, f.W-x)
	if y < 0 || y >= len(f.rows) || w <= 0 {
		return
	}
	f.rows[y] = append(f.rows[y], piece{x: x, w: w, line: line, fill: fill})
}

// render writes p, with its styles if styled. Each piece starts at a column
// of its own: a character the terminal draws wider than thought moves
// nothing but the rest of its piece.
func (p piece) render(b *strings.Builder, styled bool) {
	left := p.w
	for _, s := range p.line {
		if left <= 0 {
			break
		}
		text := s.Text
		if Width(text) > left {
			text = Cut(text, left)
		}
		if styled {
			b.WriteString(s.Style.sequence())
		}
		b.WriteString(text)
		left -= Width(text)
	}
	if left > 0 {
		if styled {
			b.WriteString(p.fill.sequence())
		}
		b.WriteString(strings.Repeat(" ", left))
	}
}

// Row is the text of row y, without styles.
func (f *Frame) Row(y int) string {
	var b strings.Builder
	at := 0
	for _, p := range f.rows[y] {
		b.WriteString(strings.Repeat(" ", max(p.x-at, 0)))
		p.render(&b, false)
		at = p.x + p.w
	}
	return strings.TrimRight(b.String(), " ")
}

// String is the text of the frame, for tests.
func (f *Frame) String() string {
	rows := make([]string, len(f.rows))
	for y := range f.rows {
		rows[y] = f.Row(y)
	}
	return strings.Join(rows, "\n")
}

// Screen draws frames, writing only the rows that changed.
type Screen struct {
	out  io.Writer
	w, h int
	rows []string
}

// NewScreen returns a screen that draws to out.
func NewScreen(out io.Writer) *Screen { return &Screen{out: out} }

// Redraw has the next frame drawn whole, whatever the terminal shows.
func (s *Screen) Redraw() { s.rows = nil }

// Draw shows f.
func (s *Screen) Draw(f *Frame) error {
	var b strings.Builder
	// The terminals that know it show the frame at once, not row by row.
	b.WriteString("\x1b[?2026h\x1b[?25l")
	if s.rows == nil || s.w != f.W || s.h != f.H {
		s.w, s.h, s.rows = f.W, f.H, make([]string, f.H)
		b.WriteString("\x1b[0m\x1b[2J")
	}
	for y, pieces := range f.rows {
		var row strings.Builder
		for _, p := range pieces {
			fmt.Fprintf(&row, "\x1b[%d;%dH", y+1, p.x+1)
			p.render(&row, true)
		}
		if row.String() == s.rows[y] {
			continue
		}
		s.rows[y] = row.String()
		// The row is cleared first: what the frame before drew wider than
		// thought would stay.
		fmt.Fprintf(&b, "\x1b[0m\x1b[%d;1H\x1b[K%s", y+1, row.String())
	}
	b.WriteString("\x1b[0m")
	if f.Cursor {
		fmt.Fprintf(&b, "\x1b[%d;%dH\x1b[?25h", f.CursorY+1, f.CursorX+1)
	}
	b.WriteString("\x1b[?2026l")
	_, err := io.WriteString(s.out, b.String())
	return err
}
