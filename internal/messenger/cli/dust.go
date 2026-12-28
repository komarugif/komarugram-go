// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"image"
	"math"
	"time"

	"github.com/gdamore/tcell/v2"
)

// The dust of spoilers, as Telegram's: points that drift over what is covered
// and go out, drawn with the dots of Braille, two by four in a cell.
//
// The widgets fill spoilers with spoilerMark in the style cover, whatever the
// terminal is. The dust takes the place of these cells once the frame is
// drawn, and moves between frames by itself: a step draws no widget and asks
// the store for nothing.

const (
	// dustStep is how often the dust moves.
	dustStep = 100 * time.Millisecond
	// dustPoints is how many points each cell has.
	dustPoints = 6
	// A point lives for so many steps, at least and at most, and drifts by at
	// most so many dots in one.
	dustShort, dustLong = 8, 22
	dustDrift           = 0.16
	// brailleBlank is the character of Braille without dots.
	brailleBlank = '\u2800'
)

// dustColors are the colors of the dust, each cell of one: that of the text,
// whatever the terminal's is, and a gray for some to be farther. A dot is a
// pixel or two, and gray ones alone were hardly seen.
var dustColors = []tcell.Color{tcell.ColorDefault, tcell.ColorDefault, tcell.NewHexColor(0x949494)}

// brailleDots are the bits of the dots of a cell, by row and column.
var brailleDots = [4][2]uint8{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}

// dust is what of the screen is under spoilers. All but due belongs to Run's
// goroutine.
type dust struct {
	// braille is whether the terminal likely has the characters.
	braille bool
	screen  tcell.Screen
	cells   map[image.Point]dustCell
	// due is told as the dust is to move, and armed while that is awaited.
	due   chan struct{}
	armed bool
}

// dustCell is a cell under a spoiler.
type dustCell struct {
	style tcell.Style
	// reversed is a cell of a row in reverse, whose color is that of the row.
	reversed bool
	dots     uint8
}

func newDust() dust {
	return dust{cells: map[image.Point]dustCell{}, due: make(chan struct{}, 1)}
}

// dusty reports whether spoilers are animated.
func (a *App) dusty() bool {
	return a.dust.braille && !a.Preferences.Global().Terminal.StillSpoilers
}

// drawDust draws the dust over the spoilers of the frame drawn.
func (a *App) drawDust(screen tcell.Screen) {
	d := &a.dust
	clear(d.cells)
	b, ok := screen.(interface{ Braille() bool })
	d.screen, d.braille = screen, ok && b.Braille()
	if !a.dusty() {
		return
	}
	w, h := screen.Size()
	for y := range h {
		for x := range w {
			r, _, style, _ := screen.GetContent(x, y)
			if r != spoilerMark {
				continue
			}
			if fg, _, attrs := style.Decompose(); fg == coverColor && attrs&tcell.AttrBold != 0 {
				d.cells[image.Pt(x, y)] = dustCell{style: style.Bold(false), reversed: attrs&tcell.AttrReverse != 0}
			}
		}
	}
	a.scatter()
}

// scatter draws the dust as it is now, and has it move on while the terminal
// has the keyboard: out of sight it would only cost.
func (a *App) scatter() {
	d := &a.dust
	if len(d.cells) == 0 {
		return
	}
	step := a.Now().UnixMilli() / dustStep.Milliseconds()
	for at, cell := range d.cells {
		cell.dots = 0
		d.cells[at] = cell
	}
	for at := range d.cells {
		for i := range dustPoints {
			dot := dustPoint(at, i, step)
			in := image.Pt(floorDiv(dot.X, 2), floorDiv(dot.Y, 4))
			if cell, ok := d.cells[in]; ok {
				cell.dots |= brailleDots[dot.Y-4*in.Y][dot.X-2*in.X]
				d.cells[in] = cell
			}
		}
	}
	for at, cell := range d.cells {
		if cell.dots == 0 {
			// No holes: a cell left by its points has one that stands.
			cell.dots = 1 << (dustRandom(at, dustPoints, step/dustLong) % 8)
		}
		style := cell.style
		if cell.reversed || d.screen.Colors() < 256 {
			// The nearest gray of a terminal of few colors is the light one,
			// not seen on white.
			style = style.Foreground(tcell.ColorDefault)
		} else {
			style = style.Foreground(dustColors[dustRandom(at, dustPoints+1, 0)%uint64(len(dustColors))])
		}
		d.screen.SetContent(at.X, at.Y, brailleBlank+rune(cell.dots), nil, style)
	}
	if a.focused && !d.armed {
		d.armed = true
		time.AfterFunc(dustStep, func() { d.due <- struct{}{} })
	}
}

// moveDust draws the next step of the dust on the frame there is.
func (a *App) moveDust() {
	a.dust.armed = false
	if len(a.dust.cells) == 0 || !a.focused || a.quit {
		return
	}
	a.scatter()
	a.dust.screen.Show()
}

// dustPoint is the dot of the screen point i of a cell is on at a step: born
// somewhere in the cell, it drifts its own way until its life is over, and is
// born anew elsewhere. The same is asked and answered whatever was before, so
// that nothing is kept of the points.
func dustPoint(cell image.Point, i int, step int64) image.Point {
	own := dustRandom(cell, i, -1)
	life := dustShort + int64(own%(dustLong-dustShort+1))
	step += int64(own >> 32 % uint64(life))
	r := dustRandom(cell, i, step/life)
	// Parts of the number are as good as numbers of their own.
	part := func(shift int) float64 { return float64(r>>shift&0xffff) / 0x10000 }
	angle, speed, age := 2*math.Pi*part(0), dustDrift*(0.3+0.7*part(16)), float64(step%life)
	x := float64(2*cell.X) + 2*part(32) + math.Cos(angle)*speed*age
	y := float64(4*cell.Y) + 4*part(48) + math.Sin(angle)*speed*age
	return image.Pt(int(math.Floor(x)), int(math.Floor(y)))
}

// dustRandom is a number at random, the same for the same cell, point and
// turn (splitmix64).
func dustRandom(cell image.Point, i int, turn int64) uint64 {
	z := uint64(cell.X)<<40 ^ uint64(cell.Y)<<20 ^ uint64(i)
	for _, more := range [2]uint64{uint64(turn), 0} {
		z += more + 0x9e3779b97f4a7c15
		z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
		z = (z ^ z>>27) * 0x94d049bb133111eb
		z ^= z >> 31
	}
	return z
}

func floorDiv(a, b int) int {
	if a < 0 {
		return -((b - 1 - a) / b)
	}
	return a / b
}
