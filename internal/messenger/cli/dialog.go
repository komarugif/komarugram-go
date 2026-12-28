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
	// at is the row chosen.
	at int
}

// choice is a row of a dialog: a checkbox, or a button, which closes it.
type choice struct {
	text string
	on   *bool
	act  func()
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
			if k.Rune() == ' ' {
				p.press(d.at)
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
		if image.Pt(x, y).In(at) {
			p.press(i)
			return
		}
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
	if room := h - len(d.rows) - 3; len(body) > room {
		// The start tells the most, of an address its site.
		if body = body[:max(room, 0)]; room > 0 {
			body[room-1] = append(body[room-1], span{"…", dim})
		}
	}
	height := len(body) + len(d.rows) + 3
	left, top := x+(p.width()-w)/2, y+(h-height)/2
	p.frame.SetRect(left, top, w, height)
	p.frame.SetTitle(tview.Escape(" " + terminal.Cut(d.title, w-4) + " "))
	p.frame.Draw(screen)
	at := top + 1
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
		put(screen, left+1, at, w-2, styled(mark+c.text, style), style)
		p.rows = append(p.rows, image.Rect(left+1, at, left+w-1, at+1))
		at++
	}
}

func (p *dialogView) width() int {
	_, _, w, _ := p.GetRect()
	return w
}
