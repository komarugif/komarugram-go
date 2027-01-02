// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"image"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/terminal"
)

// dialog is a question asked over the chat.
type dialog struct {
	title string
	// text is what it is about, shown whole as far as there is room.
	text []line
	rows []choice
	// at is the row chosen, and main the one Enter presses on a row that only
	// changes what it has.
	at, main int
	// picture is rows drawn as they are over the text, in the middle.
	picture []line
}

// choice is a row of a dialog: a checkbox, a button, which closes it, or what ←
// and → change by step, which has a value.
type choice struct {
	text string
	on   *bool
	act  func()

	value func() string
	step  func(by int)
	// leap is step for PgUp and PgDn, and digit takes one written; nil for none.
	leap  func(by int)
	digit func(r rune)
}

// ask opens d.
func (a *App) ask(d *dialog) { a.dialog = d }

// dialogView draws the dialog, and takes its keys.
type dialogView struct {
	*tview.Box
	a     *App
	frame *tview.Box
	// rows is where the rows of the frame drawn are.
	rows []image.Rectangle
}

func newDialogView(a *App) *dialogView {
	return &dialogView{Box: tview.NewBox(), a: a, frame: tview.NewBox().SetBorder(true)}
}

// press does what row i is for.
func (p *dialogView) press(i int) {
	d := p.a.dialog
	d.at = i
	if d.rows[i].step != nil {
		i = d.main
	}
	if c := d.rows[i]; c.on != nil {
		*c.on = !*c.on
	} else {
		p.a.dialog = nil
		if c.act != nil {
			c.act()
		}
	}
}

func (p *dialogView) InputHandler() func(*tcell.EventKey, func(tview.Primitive)) {
	return p.WrapInputHandler(func(k *tcell.EventKey, _ func(tview.Primitive)) {
		d := p.a.dialog
		if d == nil {
			return
		}
		n := len(d.rows)
		c := d.rows[d.at]
		switch k.Key() {
		case tcell.KeyLeft, tcell.KeyRight, tcell.KeyPgUp, tcell.KeyPgDn:
			change, by := c.step, 1
			if k.Key() == tcell.KeyPgUp || k.Key() == tcell.KeyPgDn {
				change = c.leap
			}
			if k.Key() == tcell.KeyLeft || k.Key() == tcell.KeyPgUp {
				by = -1
			}
			if change != nil {
				change(by)
				return
			}
		}
		switch k.Key() {
		case tcell.KeyEscape:
			p.a.dialog = nil
		case tcell.KeyUp, tcell.KeyLeft, tcell.KeyBacktab:
			d.at = (d.at + n - 1) % n
		case tcell.KeyDown, tcell.KeyRight, tcell.KeyTab:
			d.at = (d.at + 1) % n
		case tcell.KeyEnter:
			p.press(d.at)
		case tcell.KeyRune:
			if r := k.Rune(); r == ' ' && c.step == nil {
				p.press(d.at)
			} else if r >= '0' && r <= '9' && c.digit != nil {
				c.digit(r)
			}
		}
	})
}

// mouse takes a click on a row, or beside the dialog, which closes it.
func (p *dialogView) mouse(x, y int, click bool, _ int) {
	if !click {
		return
	}
	for i, at := range p.rows {
		if !image.Pt(x, y).In(at) {
			continue
		}
		if c := p.a.dialog.rows[i]; c.step != nil {
			// Its halves are the ways to less and to more.
			p.a.dialog.at = i
			if x < (at.Min.X+at.Max.X)/2 {
				c.step(-1)
			} else {
				c.step(1)
			}
			return
		}
		p.press(i)
		return
	}
	if !p.frame.InRect(x, y) {
		p.a.dialog = nil
	}
}

// dialogWidth is the most cells a dialog takes.
const dialogWidth = 64

func (p *dialogView) Draw(screen tcell.Screen) {
	d := p.a.dialog
	x, y, w, h := p.GetRect()
	p.rows = p.rows[:0]
	if d == nil || w < 12 || h < len(d.rows)+3 {
		return
	}
	w = min(w, dialogWidth)
	var body []line
	for _, text := range d.text {
		for _, s := range text {
			for _, row := range terminal.Wrap(s.text, w-4) {
				body = append(body, styled(row, s.style))
			}
		}
	}
	picture := d.picture
	if len(picture) > h-len(d.rows)-3 {
		picture = nil
	}
	if room := h - len(d.rows) - 3 - len(picture); len(body) > room {
		// The start tells the most, of an address its site.
		if body = body[:max(room, 0)]; room > 0 {
			body[room-1] = append(body[room-1], span{"…", dim})
		}
	}
	height := len(picture) + len(body) + len(d.rows) + 3
	left, top := x+(p.width()-w)/2, y+(h-height)/2
	p.frame.SetRect(left, top, w, height)
	p.frame.SetTitle(tview.Escape(" " + terminal.Cut(d.title, w-4) + " "))
	p.frame.Draw(screen)
	at := top + 1
	for _, row := range picture {
		put(screen, left+1, at, w-2, append(styled(repeat(" ", (w-2-row.width())/2), plain), row...), plain)
		at++
	}
	for _, row := range body {
		put(screen, left+1, at, w-2, append(styled(" ", plain), row...), plain)
		at++
	}
	put(screen, left+1, at, w-2, nil, plain)
	at++
	for i, c := range d.rows {
		style, mark := plain, " "
		if i == d.at {
			style = inverse
		}
		if c.on != nil {
			mark = " [ ] "
			if *c.on {
				mark = " [x] "
			}
		}
		text := c.text
		if c.value != nil {
			if text += ":  " + c.value(); i == d.at {
				text = c.text + ": ‹ " + c.value() + " ›"
			}
		}
		put(screen, left+1, at, w-2, styled(mark+text, style), style)
		p.rows = append(p.rows, image.Rect(left+1, at, left+w-1, at+1))
		at++
	}
}

func (p *dialogView) width() int {
	_, _, w, _ := p.GetRect()
	return w
}
