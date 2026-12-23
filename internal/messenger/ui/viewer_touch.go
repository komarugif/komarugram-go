// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/model"
)

// Fingers on the media viewer, as Telegram for Android's PhotoViewer takes
// them: two zoom the picture and move it, one moves an enlarged one, and
// goes to a neighbour or closes the viewer over one that fits; a double tap
// on a photo enlarges it there, or fits it again.

const (
	// viewerSwipe is how far a finger goes for a neighbour, and
	// viewerSwipeClose for the viewer to close; a flick, over within
	// viewerFlickTime, goes viewerFlick.
	viewerSwipe      = unit.Dp(80)
	viewerSwipeClose = unit.Dp(110)
	viewerFlick      = unit.Dp(24)
	viewerFlickTime  = 250 * time.Millisecond
	// viewerDoubleTap is how soon a second tap comes, and how much it
	// enlarges the photo at least.
	viewerDoubleTap     = 300 * time.Millisecond
	viewerDoubleTapZoom = 2.5
)

type viewerSwipeAxis uint8

const (
	swipeNone viewerSwipeAxis = iota
	swipeItems
	swipeClose
)

type viewerFinger struct {
	id pointer.ID
	at f32.Point
}

type viewerTouch struct {
	// fingers are those on the picture, two at most; pinched is set once
	// there were two, until all are lifted: no tap or swipe comes of them.
	fingers []viewerFinger
	pinched bool
	// start and since are where and when the first came down.
	start f32.Point
	since time.Duration
	axis  viewerSwipeAxis
	// moved tells the finger went too far for a tap.
	moved bool
	// shift is how far the picture is drawn from its place, following the
	// finger, or going back.
	shift f32.Point
	last  time.Time
	// tapped is when, and tapAt where, the last tap was.
	tapped time.Duration
	tapAt  f32.Point
}

func (t *viewerTouch) finger(id pointer.ID) int {
	for i, f := range t.fingers {
		if f.id == id {
			return i
		}
	}
	return -1
}

// lift forgets every finger.
func (t *viewerTouch) lift() {
	t.fingers, t.pinched, t.axis, t.moved = t.fingers[:0], false, swipeNone, false
}

// step brings the picture back to its place once no finger holds it, and
// reports whether it goes on.
func (t *viewerTouch) step(now time.Time, animate bool) bool {
	dt := min(now.Sub(t.last), 50*time.Millisecond)
	t.last = now
	if t.axis != swipeNone || t.shift == (f32.Point{}) {
		return false
	}
	t.shift = t.shift.Mul(float32(math.Exp(-float64(dt) / float64(zoomTau))))
	if !animate || t.shift.X*t.shift.X+t.shift.Y*t.shift.Y < 1 {
		t.shift = f32.Point{}
	}
	return t.shift != (f32.Point{})
}

// touchEvents takes e, of a finger over the picture of items[i].
func (v *mediaViewer) touchEvents(gtx layout.Context, e pointer.Event, items []model.Message, i int, view image.Rectangle, native image.Point, fit float32) {
	t, z := &v.touch, &v.zoom
	center := layout.FPt(view.Min.Add(view.Max)).Mul(.5)
	switch e.Kind {
	case pointer.Press:
		if t.finger(e.PointerID) >= 0 || len(t.fingers) == 2 {
			return
		}
		t.fingers = append(t.fingers, viewerFinger{e.PointerID, e.Position})
		if len(t.fingers) == 1 {
			t.start, t.since, t.moved, t.pinched, t.axis = e.Position, e.Time, false, false, swipeNone
			return
		}
		t.pinched, t.axis = true, swipeNone
		// The fingers are the picture's, and click nothing.
		for _, f := range t.fingers {
			gtx.Execute(pointer.GrabCmd{Tag: z, ID: f.id})
		}
	case pointer.Drag:
		n := t.finger(e.PointerID)
		if n < 0 {
			return
		}
		was := t.fingers[n].at
		t.fingers[n].at = e.Position
		if len(t.fingers) == 2 {
			if native != (image.Point{}) {
				other := t.fingers[1-n].at
				z.pinch(was.Add(other).Mul(.5).Sub(center), e.Position.Add(other).Mul(.5).Sub(center),
					distance(e.Position, other)/max(distance(was, other), 1), fit, native, view.Size())
			}
			return
		}
		if !t.moved && movedOff(gtx, t.start, e.Position) {
			t.moved = true
			gtx.Execute(pointer.GrabCmd{Tag: z, ID: e.PointerID})
			if d := e.Position.Sub(t.start); t.pinched || z.overflows(native, view.Size()) {
				t.axis = swipeNone
			} else if abs32(d.X) > abs32(d.Y) {
				t.axis = swipeItems
			} else if !v.standalone {
				t.axis = swipeClose
			}
		}
		if !t.moved {
			return
		}
		switch d := e.Position.Sub(t.start); t.axis {
		case swipeItems:
			if d.X > 0 && i == 0 || d.X < 0 && i == len(items)-1 {
				d.X /= 3 // Nothing is there.
			}
			t.shift = f32.Pt(d.X, 0)
		case swipeClose:
			t.shift = f32.Pt(0, d.Y)
		default:
			z.panBy(e.Position.Sub(was), native, view.Size())
		}
	case pointer.Release:
		n := t.finger(e.PointerID)
		if n < 0 {
			return
		}
		t.fingers = append(t.fingers[:n], t.fingers[n+1:]...)
		if len(t.fingers) > 0 {
			// The one left goes on moving the picture, from where it is.
			t.moved = true
			return
		}
		if t.pinched {
			z.settle(fit)
		}
		axis, moved, pinched, d := t.axis, t.moved, t.pinched, e.Position.Sub(t.start)
		flick := e.Time-t.since < viewerFlickTime
		t.lift()
		switch {
		case pinched:
		case axis == swipeItems && swiped(gtx, d.X, viewerSwipe, flick):
			if d.X > 0 {
				v.show(items, i-1, true)
			} else {
				v.show(items, i+1, true)
			}
		case axis == swipeClose && swiped(gtx, d.Y, viewerSwipeClose, flick):
			v.tips.hide()
			v.dismiss()
		case !moved:
			v.tap(gtx, e, items[i], view, center, native, fit)
		}
	case pointer.Cancel:
		t.lift()
		z.settle(fit)
	}
	gtx.Execute(op.InvalidateCmd{})
}

// swiped reports whether a finger went d far enough, for a swipe of limit
// or for a flick.
func swiped(gtx layout.Context, d float32, limit unit.Dp, flick bool) bool {
	return abs32(d) >= float32(gtx.Dp(limit)) || flick && abs32(d) >= float32(gtx.Dp(viewerFlick))
}

// tap enlarges a photo at its second tap, or fits it again. The zones at the
// sides, and a video, have clicks of their own.
func (v *mediaViewer) tap(gtx layout.Context, e pointer.Event, item model.Message, view image.Rectangle, center f32.Point, native image.Point, fit float32) {
	t, z := &v.touch, &v.zoom
	side := float32(gtx.Dp(viewerSide))
	if item.Kind != model.MessagePhoto || native == (image.Point{}) || e.Position.X < float32(view.Min.X)+side || e.Position.X > float32(view.Max.X)-side {
		t.tapped = 0
		return
	}
	near := distance(e.Position, t.tapAt) <= float32(gtx.Dp(viewerFlick))
	if t.tapped == 0 || e.Time-t.tapped > viewerDoubleTap || !near {
		t.tapped, t.tapAt = e.Time, e.Position
		return
	}
	t.tapped = 0
	if z.active() {
		z.unzoom(fit)
		return
	}
	z.zoomBy(max(viewerDoubleTapZoom, 1/fit), e.Position.Sub(center), fit)
}

func distance(a, b f32.Point) float32 {
	d := a.Sub(b)
	return float32(math.Hypot(float64(d.X), float64(d.Y)))
}

// pinch scales the picture by factor at once, with the fingers, its point
// under from going to to; both are relative to the stage's centre.
func (z *viewerZoom) pinch(from, to f32.Point, factor, fit float32, native, view image.Point) {
	if !z.active() {
		z.scale, z.offset = fit, f32.Point{}
	}
	point := from.Sub(z.offset).Div(z.scale)
	z.scale = min(max(z.scale*factor, fit), max(fit, zoomMax))
	z.offset = clampOffset(to.Sub(point.Mul(z.scale)), z.scale, native, view)
	z.target, z.goal, z.anchored = z.scale, z.offset, false
}

// settle has a picture pinched back to its fitted size follow the window
// again.
func (z *viewerZoom) settle(fit float32) {
	if z.active() && z.target <= fit*1.0001 {
		z.scale, z.target = 0, 0
		z.offset, z.goal = f32.Point{}, f32.Point{}
	}
}
