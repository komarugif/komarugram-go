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
// goes to a neighbour (viewer_swipe.go) or closes the viewer over one that
// fits; a double tap on a photo enlarges it there, or fits it again. The mouse
// goes to a neighbour the same way.

const (
	// viewerSwipe is how far a finger goes for a neighbour, unless it is
	// fast (viewerFling), and viewerSwipeClose for the viewer to close; a
	// flick, over within viewerFlickTime, goes viewerFlick.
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
	// mouse is set while the finger is the mouse's button.
	mouse bool
	// from is the shift the swipe began at: a finger may catch the pictures
	// on their way.
	from float32
	// moved tells the finger went too far for a tap.
	moved bool
	// shift is how far the picture is drawn from its place, following the
	// finger, or going back.
	shift f32.Point
	// speed is the finger's across, in pixels a second, as of at, when it
	// was at x.
	speed, x float32
	at       time.Duration
	// going is set while the picture is on its way to its place, from begin
	// or, fading, by crossfading; way is how much of it is behind. See
	// viewer_swipe.go.
	going, fading bool
	begin         f32.Point
	way           float32
	spring        playerSpring
	// row is how far apart the pictures lie, and last the time of the last
	// frame, or of this one from its start; turned is when the viewer went to another picture.
	row          float32
	last, turned time.Time
	// shown is the current picture as the last frame drew it, less the
	// shift, and left the one gone from, until it is out of sight.
	shown, left viewerShown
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
	t.fingers, t.pinched, t.axis, t.moved, t.mouse = t.fingers[:0], false, swipeNone, false, false
}

// follow takes the speed of the finger from where it is now.
func (t *viewerTouch) follow(e pointer.Event) {
	if dt := e.Time - t.at; dt > 0 {
		// The last moves say more than one of them, a millisecond long.
		k := float32(min(1, dt.Seconds()/.03))
		t.speed += ((e.Position.X-t.x)/float32(dt.Seconds()) - t.speed) * k
		t.x, t.at = e.Position.X, e.Time
	}
}

// mouseSwipes reports whether e, of the mouse, is of a swipe: its button
// pressed over a picture that fits, and all that comes until it is let go.
func (v *mediaViewer) mouseSwipes(e pointer.Event, native, view image.Point) bool {
	t := &v.touch
	if e.Source != pointer.Mouse {
		return false
	}
	switch e.Kind {
	case pointer.Press:
		return len(t.fingers) == 0 && e.Buttons == pointer.ButtonPrimary && !v.zoom.overflows(native, view)
	case pointer.Drag, pointer.Release:
		return t.mouse
	}
	return false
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
			t.mouse = e.Source == pointer.Mouse
			t.speed, t.x, t.at = 0, e.Position.X, e.Time
			return
		}
		t.pinched, t.axis = true, swipeNone
		// What one of them had shifted goes back meanwhile.
		t.settle(0)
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
		t.follow(e)
		if !t.moved && movedOff(gtx, t.start, e.Position) {
			t.moved, t.from = true, t.shift.X
			d := e.Position.Sub(t.start)
			across := abs32(d.X) > abs32(d.Y)
			switch {
			case t.pinched:
			case t.from != 0:
				// Caught on their way, the pictures go on along it.
				t.axis = swipeItems
			case z.overflows(native, view.Size()):
				// An enlarged picture moves, until its edge is reached.
				if across && z.atEdge(d.X, native, view.Size()) {
					t.axis = swipeItems
				}
			case across:
				t.axis = swipeItems
			case !v.standalone && !t.mouse:
				t.axis = swipeClose
			}
			if !t.mouse || t.axis != swipeNone {
				gtx.Execute(pointer.GrabCmd{Tag: z, ID: e.PointerID})
			}
		}
		if !t.moved {
			return
		}
		switch d := e.Position.Sub(t.start); t.axis {
		case swipeItems:
			x := t.from + d.X
			if x > 0 && i == 0 || x < 0 && i == len(items)-1 {
				x /= 3 // Nothing is there.
			}
			t.shift = f32.Pt(x, 0)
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
		axis, moved, pinched, mouse, d := t.axis, t.moved, t.pinched, t.mouse, e.Position.Sub(t.start)
		flick := e.Time-t.since < viewerFlickTime
		t.follow(e)
		t.lift()
		switch {
		case pinched:
		case axis == swipeItems:
			x, dir, speed := t.from+d.X, 0, t.speed
			switch {
			case abs32(speed) >= float32(gtx.Dp(viewerFling)):
				// It goes where it was thrown, or back when that is
				// against its way.
				if t.from != 0 || x*speed > 0 {
					x, dir = speed, 1
				}
			case abs32(x) >= float32(gtx.Dp(viewerSwipe)):
				dir = 1
			}
			if x > 0 {
				dir = -dir
			}
			if dir != 0 && i+dir >= 0 && i+dir < len(items) {
				// However soon after the last one.
				t.turned = time.Time{}
				v.show(items, i+dir, true)
			}
			t.settle(speed)
		case axis == swipeClose && swiped(gtx, d.Y, viewerSwipeClose, flick):
			v.tips.hide()
			v.dismiss()
		case !moved && !mouse:
			v.tap(gtx, e, items[i], view, center, native, fit)
		case axis == swipeClose:
			t.settle(0)
		}
	case pointer.Cancel:
		t.lift()
		t.settle(0)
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
	side := float32(0)
	if viewerSides(gtx, view.Dx()) {
		side = float32(gtx.Dp(viewerSide))
	}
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

// atEdge reports whether an enlarged picture has no more to show in the
// direction it is dragged to, to the right for d above 0.
func (z *viewerZoom) atEdge(d float32, native, view image.Point) bool {
	most := clampOffset(f32.Pt(float32(math.Copysign(math.MaxFloat32/4, float64(d))), 0), z.scale, native, view)
	return abs32(most.X-z.offset.X) < 1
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
