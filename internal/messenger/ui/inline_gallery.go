// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"cmp"
	"image"

	"gioui.org/io/key"
	"gioui.org/layout"

	"komarugram/internal/messenger/model"
)

// The list scrolls by lines, the keyboard and menu address individual
// results. Keep their geometry together across frames, including a list's
// one result per line.
type inlineGrid struct {
	width, gap, count, height, viewport int
	scale                               float32
	lines                               []inlineLine
}

type inlineLine struct {
	first, end, height int
}

func (b *inlinePanel) arrange(gtx layout.Context, width, gap int) {
	g := &b.grid
	if g.width == width && g.scale == gtx.Metric.PxPerDp && g.count == len(b.rows) {
		return
	}
	anchor := 0
	if pos := b.list.Position; pos.First < len(g.lines) {
		anchor = g.lines[pos.First].first
		if b.selected >= 0 && b.rows[b.selected].line >= pos.First && b.rows[b.selected].line < pos.First+pos.Count {
			anchor = b.selected
		}
	}
	resized := g.width != width || g.scale != gtx.Metric.PxPerDp
	*g = inlineGrid{width: width, gap: gap, scale: gtx.Metric.PxPerDp, count: len(b.rows), lines: g.lines[:0]}
	// gifRowCount takes at most four items. Only their dimensions matter.
	var tiles [4]model.PickerItem
	for first := 0; first < len(b.rows); {
		n, h := 1, gtx.Dp(84)
		var widths []int
		if b.gallery {
			items := tiles[:min(len(tiles), len(b.rows)-first)]
			for j := range items {
				r := b.rows[first+j].result
				items[j].Media.Media = cmp.Or(r.Content, r.Thumb)
			}
			n = gifRowCount(items, width, gtx.Dp(100))
			widths, h = gifWidths(items[:n], width, gap)
			// A lone portrait at the end must still fit in the panel.
			h = min(h, gtx.Dp(220))
		}
		x := 0
		for j, r := range b.rows[first : first+n] {
			w := width
			if b.gallery {
				w = widths[j]
			}
			r.line = len(g.lines)
			r.box = image.Rect(x, 0, x+w, h)
			x += w + gap
		}
		if b.gallery && first+n < len(b.rows) {
			h += gap
		}
		g.lines = append(g.lines, inlineLine{first, first + n, h})
		g.height += h
		first += n
	}
	if resized && len(b.rows) > 0 {
		b.list.ScrollTo(b.rows[anchor].line)
	}
}

func (b *inlinePanel) move(k key.Name) {
	if len(b.grid.lines) == 0 {
		return
	}
	i := b.selected
	switch {
	case i < 0:
		i = 0
	case k == key.NameLeftArrow:
		i = max(0, i-1)
	case k == key.NameRightArrow:
		i = min(len(b.rows)-1, i+1)
	default:
		delta := 1
		if k == key.NameUpArrow {
			delta = -1
		}
		line := b.rows[i].line + delta
		if line < 0 || line >= len(b.grid.lines) {
			return
		}
		// Adjacent lines can have different numbers of tiles. Pick the one
		// under the centre of this tile, taking the nearest edge in a gap.
		x := b.rows[i].box.Min.X + b.rows[i].box.Dx()/2
		next := b.grid.lines[line]
		i = next.first
		for i+1 < next.end && x >= b.rows[i].box.Max.X+b.grid.gap/2 {
			i++
		}
	}
	b.selected = i
	b.reveal(i)
}

func (b *inlinePanel) reveal(i int) {
	line := b.rows[i].line
	pos := b.list.Position
	if line <= pos.First || pos.Count == 0 {
		b.list.ScrollTo(line)
	} else if line >= pos.First+pos.Count-1 {
		// Scroll just enough to expose the full tile, even for unequal heights.
		space := b.grid.viewport - b.grid.lines[line].height
		for line > 0 && space >= b.grid.lines[line-1].height {
			line--
			space -= b.grid.lines[line].height
		}
		b.list.ScrollTo(line)
	}
}
