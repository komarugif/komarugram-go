// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"image"
	"math"
	"time"

	"komarugram/internal/messenger/model"
)

// A picture is uncovered by a wave, as in the client with windows: from where
// it was clicked on, or from its middle by a key, the dust gives way to the
// picture. The wave goes over a picture drawn with characters, a cell at a
// time; where the terminal shows it in pixels, that comes over it after.

const (
	// The wave goes at the speed of the windows' own, 360 dp a second, where
	// a row is about 16 dp high, and takes as long at least and at most.
	waveSpeed           = 360. / 16
	waveShort, waveLong = 100 * time.Millisecond, 1250 * time.Millisecond
	// waveEdge is how many rows the edge of the wave is uneven by, being of
	// dust.
	waveEdge = 1.2
)

// wave uncovers a picture.
type wave struct {
	// from is the cell of the picture it starts at, its middle when centered.
	from     image.Point
	centered bool
	// started is when it did: once there was something to uncover.
	started time.Time
}

// reveal uncovers what m has under spoilers, its picture by a wave from a cell
// of it, or from its middle when from is nil.
func (a *App) reveal(v *chatView, m model.Message, from *image.Point) {
	id := m.Key.MessageID
	if isTimed(m) {
		// It counts down once it is seen: only opened is it shown.
		return
	}
	if a.hidden(v, m) && a.dusty() {
		w := &wave{centered: from == nil}
		if from != nil {
			w.from = *from
		}
		v.waves[id] = w
	}
	v.revealed[id] = true
}

// conceal covers it again.
func (v *chatView) conceal(id model.MessageID) {
	delete(v.waves, id)
	v.revealed[id] = false
}

// concealAll covers all that was uncovered.
func (v *chatView) concealAll() {
	clear(v.waves)
	clear(v.revealed)
}

// covering is the rows of a picture of size under a spoiler.
func covering(size image.Point) []line {
	rows := make([]line, size.Y)
	for y := range rows {
		rows[y] = styled(repeat(string(spoilerMark), size.X), cover)
	}
	return rows
}

// waved is the rows of m's picture as its wave uncovers it, false when there is
// no wave, or no more.
func (a *App) waved(v *chatView, m model.Message, box image.Point) ([]line, bool) {
	id := m.Key.MessageID
	w := v.waves[id]
	if w == nil {
		return nil, false
	}
	of, key, ok := a.pictures.keyOf(m, box)
	if !ok || !a.dusty() {
		delete(v.waves, id)
		return nil, false
	}
	rough := key
	rough.cell = image.Point{}
	p := a.draw(m, of, rough, true)
	switch {
	case p.err != nil:
		delete(v.waves, id)
		return nil, false
	case p.rows == nil:
		return covering(key.size), true
	}
	sharp := p
	if key != rough {
		// Asked for after the rough one, for which it was downloaded.
		sharp = a.draw(m, of, key, true)
	}
	now := a.Now()
	if w.started.IsZero() {
		w.started = now
	}
	radius, done := w.radius(now, key.size, a.pictures.cellShape())
	if done {
		if sharp.rows == nil && sharp.err == nil {
			return p.rows, true
		}
		delete(v.waves, id)
		return nil, false
	}
	a.waving = true
	rows := make([]line, len(p.rows))
	for y, row := range p.rows {
		rows[y] = make(line, len(row))
		for x, cell := range row {
			uneven := waveEdge * float64(dustRandom(image.Pt(x, y), 0, 0)%256) / 256
			if w.distance(image.Pt(x, y), key.size, a.pictures.cellShape())+uneven > radius {
				cell = span{string(spoilerMark), cover}
			}
			rows[y][x] = cell
		}
	}
	return rows, true
}

// distance is how far a cell of a picture of size is from where the wave
// starts, in rows; aspect is the width of a cell to its height.
func (w *wave) distance(at, size image.Point, aspect float64) float64 {
	x, y := float64(size.X-1)/2, float64(size.Y-1)/2
	if !w.centered {
		x, y = float64(min(max(w.from.X, 0), size.X-1)), float64(min(max(w.from.Y, 0), size.Y-1))
	}
	return math.Hypot((float64(at.X)-x)*aspect, float64(at.Y)-y)
}

// radius is how far the wave went by now, in rows, and whether it is over.
func (w *wave) radius(now time.Time, size image.Point, aspect float64) (radius float64, done bool) {
	reach := 0.
	for _, corner := range []image.Point{{}, {X: size.X - 1}, {Y: size.Y - 1}, size.Sub(image.Pt(1, 1))} {
		reach = max(reach, w.distance(corner, size, aspect))
	}
	reach += waveEdge
	takes := min(max(time.Duration(reach/waveSpeed*float64(time.Second)), waveShort), waveLong)
	gone := now.Sub(w.started)
	return reach * float64(gone) / float64(takes), gone >= takes
}
