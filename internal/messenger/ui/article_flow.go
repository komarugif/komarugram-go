// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"weak"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/styledtext"
)

// An article is one item of its window, and its text is laid out by spans
// and lines. The shaper keeps the last thousand of them: an article with
// more had each frame shape all of its text anew, a line pushing out of the
// cache the one the next frame starts with (a file of 30 KB took 140 ms and
// 230 MB a frame). So each leaf keeps where its text lies, and one out of
// the view is not laid out again while that holds: it gives its place, for
// what selects, copies, searches and jumps to anchors, and draws nothing.

// flowView is what of an article its texts are drawn in.
type flowView struct {
	// on is set when the view is known, exactly and in this frame: from lo
	// to hi in the article. Otherwise all is drawn.
	on     bool
	lo, hi int
	// sizing asks for the sizes of texts alone: none is drawn.
	sizing bool
}

// sees reports whether what is h high at y is drawn.
func (v flowView) sees(y, h int) bool {
	return !v.sizing && (!v.on || y <= v.hi && y+h >= v.lo)
}

// flowKey is what the places of a leaf's text depend on. Its runs do not
// change: an article written anew gets new leaves.
type flowKey struct {
	// theme gives the shaper and its fonts. The key must not keep it: a
	// hidden window lets go of its themes for their memory.
	theme    weak.Pointer[token.Theme]
	max      image.Point
	metric   unit.Metric
	locale   system.Locale
	maxLines int
	// formulas counts the leaf's formulas laid out so far.
	formulas int
}

// flowPlace is where the text of a leaf lies, from its own corner.
type flowPlace struct {
	key       flowKey
	known     bool
	dims      layout.Dimensions
	fragments []styledtext.Fragment
}

func newFlowKey(gtx layout.Context) flowKey {
	return flowKey{theme: weak.Make(wdk.GetMaterialTheme(gtx)), max: gtx.Constraints.Max, metric: gtx.Metric, locale: gtx.Locale}
}

// formulasReady counts the inline formulas of runs that are laid out, and
// asks for the others.
func (p *chatPage) formulasReady(runs []model.TextRun) int {
	n := 0
	for _, run := range runs {
		if run.Math && p.formula(run.Text, false) != nil {
			n++
		}
	}
	return n
}

// keep takes the fragments laid out at origin, in storage of its own: the
// block's is written over by its next layout.
func (f *flowPlace) keep(key flowKey, dims layout.Dimensions, fragments []styledtext.Fragment, origin image.Point) {
	f.key, f.known, f.dims = key, true, dims
	f.fragments, _ = moveFragments(f.fragments[:0], nil, fragments, image.Point{}.Sub(origin))
}

// moveFragments appends fragments, by apart, to dst, and their clusters to
// clusters.
func moveFragments(dst []styledtext.Fragment, clusters []styledtext.Cluster, fragments []styledtext.Fragment, by image.Point) ([]styledtext.Fragment, []styledtext.Cluster) {
	n := 0
	for _, f := range fragments {
		n += len(f.Clusters)
	}
	if cap(clusters) < n {
		clusters = make([]styledtext.Cluster, 0, n)
	}
	clusters = clusters[:0]
	for _, f := range fragments {
		first := len(clusters)
		for _, c := range f.Clusters {
			c.Bounds = c.Bounds.Add(by)
			clusters = append(clusters, c)
		}
		f.Clusters = clusters[first:len(clusters):len(clusters)]
		f.Bounds, f.Line = f.Bounds.Add(by), f.Line.Add(by)
		dst = append(dst, f)
	}
	return dst, clusters
}

// textFlow lays out the text of block at origin, and draws it where the
// view of its article sees it.
func (p *chatPage) textFlow(gtx layout.Context, r *messageRow, block *messageTextBlock, origin image.Point, animate bool) layout.Dimensions {
	view := r.flows
	if !view.on && !view.sizing {
		return p.drawFlow(gtx, r, block, origin, animate)
	}
	key := newFlowKey(gtx)
	key.maxLines, key.formulas = block.maxLines, p.formulasReady(r.runs[block.first:block.end])
	place, first := &block.place, len(r.text.fragments)
	if place.known && place.key == key {
		if view.sees(origin.Y, place.dims.Size.Y) {
			dims := p.drawFlow(gtx, r, block, origin, animate)
			if dims != place.dims {
				// The colors of code came, and cut its lines elsewhere.
				place.keep(key, dims, r.text.fragments[first:], origin)
			}
			return dims
		}
		r.text.fragments, block.clusters = moveFragments(r.text.fragments, block.clusters, place.fragments, origin)
		return place.dims
	}
	if view.sees(origin.Y, 0) {
		dims := p.drawFlow(gtx, r, block, origin, animate)
		place.keep(key, dims, r.text.fragments[first:], origin)
		return dims
	}
	// Out of the view, as far as is known without its height: it is laid
	// out without its glyphs, and again only if it reaches into the view.
	sizing := p.sizing
	p.sizing = true
	macro := op.Record(gtx.Ops)
	dims := p.drawFlow(gtx, r, block, origin, false)
	macro.Stop()
	p.sizing = sizing
	place.keep(key, dims, r.text.fragments[first:], origin)
	if !view.sees(origin.Y, dims.Size.Y) {
		return dims
	}
	r.text.fragments = r.text.fragments[:first]
	return p.drawFlow(gtx, r, block, origin, animate)
}

// extent is the size of leaf laid out in the constraints of gtx, drawing
// nothing and leaving no fragment behind.
func (a *articleDraw) extent(gtx layout.Context, leaf int) image.Point {
	if leaf < 0 {
		return image.Point{}
	}
	gtx.Constraints.Min = image.Point{}
	first, view := len(a.r.text.fragments), a.r.flows
	a.r.flows.sizing = true
	dims := a.p.textFlow(gtx, a.r, &a.doc.leaves[leaf], image.Point{}, false)
	a.r.flows = view
	a.r.text.fragments = a.r.text.fragments[:first]
	return dims.Size
}

// columnSizes are the widths of a table's columns, and what they were
// worked out for.
type columnSizes struct {
	key    flowKey
	widths []int
}

// columns is columnWidths, worked out again only when what it depends on
// changes: it lays out each cell twice, at widths of its own.
func (a *articleDraw) columns(gtx layout.Context, b *articleBlock, places [][]tablePlace, width, padX int) []int {
	key := newFlowKey(gtx)
	for _, row := range b.rows {
		for _, c := range row.cells {
			if c.leaf >= 0 {
				leaf := &a.doc.leaves[c.leaf]
				key.formulas += a.p.formulasReady(a.r.runs[leaf.first:leaf.end])
			}
		}
	}
	if b.sized.widths == nil || b.sized.key != key {
		b.sized = columnSizes{key: key, widths: a.columnWidths(gtx, b, places, width, padX)}
	}
	return b.sized.widths
}
