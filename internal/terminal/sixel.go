// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	imagedraw "image/draw"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/gdamore/tcell/v2"
)

// Pictures in pixels by DEC's sixels, for the terminals without kitty's
// protocol: xterm as a VT340, foot, mlterm, tmux and others.
//
// The terminal keeps no pictures: one is painted into the cells like text, in
// strips six pixels high, and is gone where text comes over it. So a picture
// is sent anew wherever it moves, and what is under one gone is written again.
// Those of a history, which scrolls, have characters under them, which show
// until they stand still (Graphic.Over).

const (
	// askAttributes has a terminal tell what it can, which all do since the
	// VT100; attribute 4 are sixels.
	askAttributes = "\x1b[c"
	// askSixels asks one that has them for the size of a cell, how many colors
	// there are and how large a picture may be at most, which for xterm is not
	// what fits in the window it has now. Many answer only some of it:
	// the attributes, asked for again, tell that nothing more is to come.
	askSixels = "\x1b[16t\x1b[?1;1;0S\x1b[?2;4;0S" + askColors + askAttributes
)

var (
	attributes  = regexp.MustCompile(`\x1b\[\?(\d+(?:;\d+)*)c`)
	sixelColors = regexp.MustCompile(`\x1b\[\?1;0;(\d{1,6})S`)
	sixelLimit  = regexp.MustCompile(`\x1b\[\?2;0;(\d{1,6});(\d{1,6})S`)
)

// hasSixels reports whether the attributes a terminal told have sixels. The
// first number is its model.
func hasSixels(told []byte) bool {
	return slices.ContainsFunc(bytes.Split(told, []byte(";"))[1:], func(a []byte) bool { return string(a) == "4" })
}

// hearSixels looks for the answers about sixels in the last of what the
// terminal sent.
func (g *graphics) hearSixels() {
	if m := sixelColors.FindSubmatch(g.tail); m != nil {
		n, _ := strconv.Atoi(string(m[1]))
		g.colors.Store(int32(n))
	}
	if m := sixelLimit.FindSubmatch(g.tail); m != nil {
		w, _ := strconv.Atoi(string(m[1]))
		h, _ := strconv.Atoi(string(m[2]))
		g.mostW.Store(int32(w))
		g.mostH.Store(int32(h))
	}
	for {
		m := attributes.FindSubmatchIndex(g.tail)
		if m == nil {
			return
		}
		has := hasSixels(g.tail[m[2]:m[3]])
		g.tail = append(g.tail[:0], g.tail[m[1]:]...)
		switch {
		case !has || g.known.Load() || g.sixel.Load():
		case !g.asked:
			g.asked = true
			g.write([]byte(askSixels))
		default:
			g.sixel.Store(true)
			g.told()
		}
	}
}

// Sixel reports whether the terminal shows pictures by sixels alone.
func (s *Screen) Sixel() bool {
	return s.graphics != nil && !s.graphics.known.Load() && s.graphics.sixel.Load()
}

// MostPixels is how large a picture by sixels may be, zero when the terminal
// did not tell.
func (s *Screen) MostPixels() image.Point {
	if s.graphics == nil {
		return image.Point{}
	}
	return image.Pt(int(s.graphics.mostW.Load()), int(s.graphics.mostH.Load()))
}

// keep has im ready to be painted in cells, by as many colors as the terminal
// has.
func (g *graphics) keep(im image.Image, cells image.Point) *Graphic {
	colors := int(g.colors.Load())
	if colors <= 0 {
		colors = g.usual
	}
	p := &Graphic{cells: cells, pixels: im.Bounds().Size(), sixels: newSixels(im, colors)}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.last++
	p.id = g.last
	g.sent[p.id] = p
	return p
}

const (
	// settled is how long a picture is to stand still before it is painted over
	// the characters that show meanwhile.
	settled = 150 * time.Millisecond
	// paintTime is after how long the pictures left are for the next frame: a
	// slow line is not to keep the keys waiting for all of them.
	paintTime = 30 * time.Millisecond
)

// Over has the terminal show under, cell by cell, where g is, until g has stood
// still for a while: as a history scrolls its pictures are characters, and g
// does not go to the terminal with each step. It is for sixels; a terminal that
// keeps pictures moves them at no cost. It belongs to the goroutine that draws.
func (g *Graphic) Over(under func(column, row int) (string, tcell.Style)) { g.under = under }

// beneath is what a cell of a picture has in it.
func (g *graphics) beneath(o owner) (r []rune, style tcell.Style, ok bool) {
	g.mu.Lock()
	of := g.sent[o.id]
	g.mu.Unlock()
	if of == nil || of.sixels == nil || of.under == nil || !o.cell.In(image.Rectangle{Max: of.cells}) {
		return nil, style, false
	}
	text, style := of.under(o.cell.X, o.cell.Y)
	if text == "" {
		text = " "
	}
	return []rune(text), style, true
}

// paint shows the frame of s, and its pictures over it. The cells under one that
// is there are locked: what is drawn in them before it, as the chat under the
// one open over it, tcell would write again, which wipes the picture. So it does
// once they are unlocked, as the picture moves or goes.
func (g *graphics) paint(s *Screen, again bool) {
	now := g.now()
	wanted := map[placement]bool{}
	for _, p := range g.placements() {
		// Past the last row the terminal would scroll.
		if over := p.at.Y + p.part.Dy() - (g.size.Y - 1); over > 0 {
			p.part.Max.Y -= over
		}
		if p.part.Dy() <= 0 {
			continue
		}
		wanted[p] = true
		if _, ok := g.since[p]; !ok {
			g.since[p] = now
		}
	}
	for p := range g.since {
		if !wanted[p] {
			delete(g.since, p)
		}
	}
	lock := func(p placement, on bool) { s.Screen.LockRegion(p.at.X, p.at.Y, p.part.Dx(), p.part.Dy(), on) }
	for p := range g.shown {
		if again || !wanted[p] {
			lock(p, false)
			delete(g.shown, p)
		}
	}
	if again {
		s.Screen.Sync()
	} else {
		s.Screen.Show()
	}
	painted, wait := false, time.Duration(-1)
	from := func(p placement) int { return p.at.Y*g.size.X + p.at.X }
	for _, p := range slices.SortedFunc(maps.Keys(wanted), func(a, b placement) int { return from(a) - from(b) }) {
		g.mu.Lock()
		of := g.sent[p.id]
		g.mu.Unlock()
		if g.shown[p] != 0 || of == nil || of.sixels == nil || p.part.Max.X > of.cells.X || p.part.Max.Y > of.cells.Y {
			continue
		}
		if of.under != nil {
			left := max(settled-now.Sub(g.since[p]), 0)
			if left > 0 || g.now().Sub(now) > paintTime {
				if wait < 0 || left < wait {
					wait = left
				}
				continue
			}
		}
		pixels := func(cell image.Point) image.Point {
			return image.Pt(cell.X*of.pixels.X/of.cells.X, cell.Y*of.pixels.Y/of.cells.Y)
		}
		var b bytes.Buffer
		// The cursor and the style are left as tcell knows them.
		fmt.Fprintf(&b, "\x1b7\x1b[%d;%dH", p.at.Y+1, p.at.X+1)
		of.sixels.write(&b, image.Rectangle{Min: pixels(p.part.Min), Max: pixels(p.part.Max)})
		b.WriteString("\x1b8")
		g.write(b.Bytes())
		g.shown[p] = 1
		lock(p, true)
		// The last strip is six pixels high, whatever is left of the picture:
		// Konsole wipes the row under it. That is written again.
		if y := p.at.Y + p.part.Dy(); y < g.size.Y {
			for x := p.at.X; x < p.at.X+p.part.Dx(); x++ {
				if g.grid[y*g.size.X+x].id == 0 {
					s.Screen.LockRegion(x, y, 1, 1, false)
					painted = true
				}
			}
		}
	}
	if painted {
		s.Screen.Show()
	}
	if wait >= 0 && !g.waiting.Swap(true) {
		time.AfterFunc(wait, func() {
			g.waiting.Store(false)
			g.told()
		})
	}
}

// sixels is a picture in the colors of a palette of its own.
type sixels struct {
	size    image.Point
	palette []color.RGBA
	// pix are the colors of the pixels, by rows; noColor leaves one as it is.
	pix []uint8
}

const (
	noColor = 255
	// mostColors is how many colors a picture has at most, noColor aside.
	mostColors = 255
)

// newSixels is im in at most so many colors, the errors of each pixel spread
// over the next, or an even sky would come in bands.
func newSixels(im image.Image, colors int) *sixels {
	b := im.Bounds()
	from := image.NewRGBA(image.Rectangle{Max: b.Size()})
	imagedraw.Draw(from, from.Rect, im, b.Min, imagedraw.Src)
	s := &sixels{size: b.Size(), palette: paletteOf(from, min(max(colors, 2), mostColors))}
	palette := make(color.Palette, len(s.palette))
	for i, c := range s.palette {
		palette[i] = c
	}
	to := image.NewPaletted(from.Rect, palette)
	if len(palette) > 0 {
		imagedraw.FloydSteinberg.Draw(to, to.Rect, from, image.Point{})
	}
	s.pix = to.Pix
	for i := range s.pix {
		if from.Pix[4*i+3] < 0x80 {
			s.pix[i] = noColor
		}
	}
	return s
}

// paletteOf is at most n colors for the pixels of im that are not transparent:
// by median cut, which parts the colors there are in halves until there are so
// many, and takes the mean of each.
func paletteOf(im *image.RGBA, n int) []color.RGBA {
	// The colors that differ by less than the cut can tell are one.
	type tone struct {
		sum   [3]int
		count int
	}
	tones := make([]tone, 1<<15)
	for i := 0; i < len(im.Pix); i += 4 {
		if im.Pix[i+3] < 0x80 {
			continue
		}
		r, g, b := im.Pix[i], im.Pix[i+1], im.Pix[i+2]
		t := &tones[int(r>>3)<<10|int(g>>3)<<5|int(b>>3)]
		t.sum[0], t.sum[1], t.sum[2], t.count = t.sum[0]+int(r), t.sum[1]+int(g), t.sum[2]+int(b), t.count+1
	}
	tones = slices.DeleteFunc(tones, func(t tone) bool { return t.count == 0 })
	if len(tones) == 0 {
		return nil
	}
	mean := func(t tone, channel int) int { return t.sum[channel] / t.count }
	type box struct {
		tones []tone
		// wide is the channel its colors differ in most, and worth how much
		// there is to gain by parting it.
		wide, worth int
	}
	boxOf := func(tones []tone) box {
		b, count, spread := box{tones: tones}, 0, -1
		for channel := range 3 {
			lo, hi := 255, 0
			for _, t := range tones {
				lo, hi = min(lo, mean(t, channel)), max(hi, mean(t, channel))
			}
			if hi-lo > spread {
				b.wide, spread = channel, hi-lo
			}
		}
		for _, t := range tones {
			count += t.count
		}
		if len(tones) > 1 {
			b.worth = count * max(spread, 1)
		}
		return b
	}
	boxes := []box{boxOf(tones)}
	for len(boxes) < n {
		most := 0
		for i, b := range boxes {
			if b.worth > boxes[most].worth {
				most = i
			}
		}
		b := boxes[most]
		if b.worth == 0 {
			break
		}
		slices.SortFunc(b.tones, func(x, y tone) int { return mean(x, b.wide) - mean(y, b.wide) })
		count, half, at := 0, 0, 0
		for _, t := range b.tones {
			count += t.count
		}
		for at = 0; at < len(b.tones)-1; at++ {
			if half += b.tones[at].count; 2*half >= count {
				at++
				break
			}
		}
		at = max(at, 1)
		boxes[most] = boxOf(b.tones[:at])
		boxes = append(boxes, boxOf(b.tones[at:]))
	}
	palette := make([]color.RGBA, len(boxes))
	for i, b := range boxes {
		var all tone
		for _, t := range b.tones {
			for channel := range 3 {
				all.sum[channel] += t.sum[channel]
			}
			all.count += t.count
		}
		palette[i] = color.RGBA{R: uint8(mean(all, 0)), G: uint8(mean(all, 1)), B: uint8(mean(all, 2)), A: 255}
	}
	return palette
}

// write puts the part of the picture as the terminal reads it. Each strip has
// the pixels of one color after those of another: a character for six pixels
// under one another.
func (s *sixels) write(b *bytes.Buffer, part image.Rectangle) {
	part = part.Intersect(image.Rectangle{Max: s.size})
	w, h := part.Dx(), part.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	// The pixels without a color stay, and a pixel is a square.
	fmt.Fprintf(b, "\x1bP0;1;0q\"1;1;%d;%d", w, h)
	for i, c := range s.palette {
		percent := func(v uint8) int { return (int(v)*100 + 127) / 255 }
		fmt.Fprintf(b, "#%d;2;%d;%d;%d", i, percent(c.R), percent(c.G), percent(c.B))
	}
	strip := make([][]uint8, len(s.palette))
	for top := part.Min.Y; top < part.Max.Y; top += 6 {
		if top > part.Min.Y {
			b.WriteByte('-')
		}
		var used []int
		for y := top; y < min(top+6, part.Max.Y); y++ {
			row := s.pix[y*s.size.X+part.Min.X:][:w]
			for x, c := range row {
				if c == noColor {
					continue
				}
				bits := strip[c]
				if bits == nil {
					bits = make([]uint8, w+1)
					strip[c] = bits
				}
				if bits[w] == 0 {
					bits[w] = 1
					used = append(used, int(c))
				}
				bits[x] |= 1 << (y - top)
			}
		}
		for i, c := range used {
			if i > 0 {
				b.WriteByte('$')
			}
			fmt.Fprintf(b, "#%d", c)
			writeRuns(b, strip[c][:w])
			clear(strip[c])
		}
	}
	b.WriteString("\x1b\\")
}

// writeRuns puts a color's pixels of a strip, what repeats counted, without the
// empty ones at the end.
func writeRuns(b *bytes.Buffer, bits []uint8) {
	for len(bits) > 0 && bits[len(bits)-1] == 0 {
		bits = bits[:len(bits)-1]
	}
	for x := 0; x < len(bits); {
		n := 1
		for x+n < len(bits) && bits[x+n] == bits[x] {
			n++
		}
		c := '?' + bits[x]
		if n > 3 {
			b.WriteByte('!')
			b.WriteString(strconv.Itoa(n))
			b.WriteByte(c)
		} else {
			for range n {
				b.WriteByte(c)
			}
		}
		x += n
	}
}
