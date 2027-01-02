// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// The pages that open over a chat's, or over a forum's list of topics (the
// comments to a post, a topic, the history of a message's edits, a chat's
// journal), slide in from the right over it, and out to the right as they
// close, while the page under them moves a part of the way.

const (
	pageSlideDuration = token.DurationMedium2
	// pageSlideUnder is how far the page under one that slides goes, of
	// its width.
	pageSlideUnder = 0.25
	// pageSlideShade is how dark the page under is once it is covered.
	pageSlideShade  = 0.12
	pageSlideShadow = unit.Dp(16)
	// pageSlideStates are the saved states of operations set apart for the
	// frame's own list, and for each of a slide's: see pageSlide.list.
	pageSlideStates = 32
)

// pageOver is what is open over a chat's page, drawn in place of it.
type pageOver uint8

const (
	pageOverNone pageOver = iota
	pageOverEdits
	pageOverScheduled
	pageOverWelcome
	pageOverJournal
	pageOverStatsPost
	pageOverPinned
)

// pagePath tells a page drawn: a section's, or a chat's with what is open
// over it.
type pagePath struct {
	section sectionKind
	chat    int64
	// thread is the topic or the discussion open over the chat.
	thread *commentsView
	over   pageOver
}

// opensOver tells whether p is a page that opens over under.
func (p pagePath) opensOver(under pagePath) bool {
	if p == under || p.section != under.section || p.chat != under.chat {
		return false
	}
	if p.thread == under.thread {
		return under.over == pageOverNone
	}
	return under.thread == nil && under.over == pageOverNone
}

// pageSlide draws the page of a place, and slides one that opens over
// another. Of the two pages only the one open is laid out: the other is
// drawn as its last frame was, so that a page closed keeps nothing alive
// but that frame.
type pageSlide struct {
	// lists take the operations of the page's frames, in turn: the last
	// frame's, that of the page on its way out, and this one's.
	lists [3]op.Ops
	// last and still are the lists of the last frame and of the page that
	// stands as it was; -1 for none.
	last, still         int
	lastPage, stillPage op.CallOp
	drawn               bool
	path                pagePath
	size                image.Point

	// moving is set while a page slides: in, when opening is set. from is
	// how far in it was as it started, and shown how far it is.
	moving, opening bool
	from, shown     float32
	// start is the frame after the one the move began in, which lays the
	// page out for the first time and may take long.
	start time.Time
	cover byte
}

// list is list i, empty. Gio tells the states op.Defer saves apart by
// numbers each list counts from 1, and lists drawn in one frame would take
// each other's: each here begins past those the ones before it may use. The
// states skipped are in a macro that nothing calls.
func (s *pageSlide) list(i int) *op.Ops {
	ops := &s.lists[i]
	ops.Reset()
	nothing := op.Record(ops).Stop()
	skipped := op.Record(ops)
	for range (i + 1) * pageSlideStates {
		op.Defer(ops, nothing)
	}
	skipped.Stop()
	return ops
}

// forget lets go of the frames kept, as when the page is not drawn: the
// next one is just there.
func (s *pageSlide) forget() {
	if s.drawn {
		*s = pageSlide{}
	}
}

// layout draws page, which tells what it drew.
func (s *pageSlide) layout(gtx layout.Context, page func(layout.Context) pagePath) layout.Dimensions {
	size := gtx.Constraints.Max
	if !s.drawn {
		s.last, s.still = -1, -1
	}
	now := 0
	for now == s.last || now == s.still {
		now++
	}
	pgtx := gtx
	pgtx.Ops = s.list(now)
	record := op.Record(pgtx.Ops)
	path := page(pgtx)
	live := record.Stop()

	animate := s.drawn && size == s.size && wdk.AnimationEnabled(gtx, wdk.AnimationSection)
	switch opening := path.opensOver(s.path); {
	case !animate, path != s.path && !opening && !s.path.opensOver(path):
		s.stop()
	case path != s.path:
		if !s.moving || s.opening == opening {
			s.shown = boolFloat(!opening)
		}
		s.stop()
		s.moving, s.opening, s.from = true, opening, s.shown
		s.still, s.stillPage = s.last, s.lastPage
		s.start = time.Time{}
	}
	if s.last >= 0 && s.last != s.still {
		s.lists[s.last].Reset()
	}
	s.last, s.lastPage, s.drawn, s.path, s.size = now, live, true, path, size
	if !s.moving {
		live.Add(gtx.Ops)
		return layout.Dimensions{Size: size}
	}

	target := boolFloat(s.opening)
	s.shown = s.from
	if s.start.IsZero() {
		if s.from != target {
			s.start = gtx.Now
		}
	} else {
		t := min(1, float64(gtx.Now.Sub(s.start))/float64(pageSlideDuration))
		s.shown += (target - s.from) * float32(token.EasingStandard.Ease(t))
		if t >= 1 {
			s.shown = target
		}
	}
	if s.shown == target {
		s.stop()
		live.Add(gtx.Ops)
		return layout.Dimensions{Size: size}
	}
	gtx.Execute(op.InvalidateCmd{})
	under, over := s.stillPage, live
	if !s.opening {
		under, over = live, s.stillPage
	}
	s.draw(gtx, under, over)
	return layout.Dimensions{Size: size}
}

// stop ends the move, and lets go of the page that stood still.
func (s *pageSlide) stop() {
	s.moving = false
	if s.still >= 0 && s.still != s.last {
		s.lists[s.still].Reset()
	}
	s.still, s.stillPage = -1, op.CallOp{}
}

// draw draws the page over as far in as it is shown. The one under it is
// cut where it begins: a translucent window shows no page through another.
func (s *pageSlide) draw(gtx layout.Context, under, over op.CallOp) {
	size := gtx.Constraints.Max
	edge := int(float32(size.X)*(1-s.shown) + .5)
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	func() {
		defer clip.Rect{Max: image.Pt(edge, size.Y)}.Push(gtx.Ops).Pop()
		func() {
			defer op.Offset(image.Pt(-int(float32(size.X)*pageSlideUnder*s.shown), 0)).Push(gtx.Ops).Pop()
			under.Add(gtx.Ops)
		}()
		paint.Fill(gtx.Ops, color.NRGBA{A: uint8(255 * pageSlideShade * s.shown)})
		wide := gtx.Dp(pageSlideShadow)
		shade := clip.Rect(image.Rect(edge-wide, 0, edge, size.Y)).Push(gtx.Ops)
		paint.LinearGradientOp{
			Stop1: f32.Pt(float32(edge-wide), 0), Stop2: f32.Pt(float32(edge), 0),
			Color2: color.NRGBA{A: 50},
		}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		shade.Pop()
	}()
	func() {
		defer op.Offset(image.Pt(edge, 0)).Push(gtx.Ops).Pop()
		over.Add(gtx.Ops)
	}()
	// The page that stands still answers nothing: what reaches it stops
	// here.
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &s.cover, Kinds: pointer.Press | pointer.Release | pointer.Scroll,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}, ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}}); !ok {
			break
		}
	}
	covered := image.Rect(0, 0, edge, size.Y)
	if !s.opening {
		covered = image.Rect(edge, 0, size.X, size.Y)
	}
	defer clip.Rect(covered).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &s.cover)
}
