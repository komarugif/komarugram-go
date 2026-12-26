// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"
	"time"

	"gio-mw/token"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/resample"
)

// How the viewer goes from a picture to another, as the music player goes from
// a cover to another (musicWindow.drawCover), on the same spring.
//
// To a neighbour, the pictures lie in a row, a window apart. The row goes with
// the finger, or with the mouse that drags it, and once let go comes to the
// picture gone to, which is the current one from then on; an arrow, a key or a
// thumbnail moves it the same way. viewerTouch.shift is how far the current one
// still is from its place. To any other, the two crossfade where they are.

const (
	// viewerSidesRoom is the narrowest window with the buttons beside the
	// picture: in a narrower one, a phone's, they would take a third of it,
	// and a swipe does what they do.
	viewerSidesRoom = unit.Dp(600)
	// viewerSwipeGap is between the pictures of the row, as in Telegram for
	// Android.
	viewerSwipeGap = unit.Dp(30)
	// viewerFling is how fast, a second, a finger lifted from the row goes to
	// the neighbour however short its way was.
	viewerFling = unit.Dp(600)
	// viewerTurnApart is how long after a picture the next one comes with
	// motion: a key held, or a wheel turned fast, shows each at once.
	viewerTurnApart = 120 * time.Millisecond
	// viewerFadeScale is how large a picture that crossfades is at its
	// faintest.
	viewerFadeScale = .94
)

// viewerSides reports whether a window width wide has room for the buttons
// beside the picture.
func viewerSides(gtx layout.Context, width int) bool { return width >= gtx.Dp(viewerSidesRoom) }

// viewerShown is a picture as it was drawn: a message's, in area.
type viewerShown struct {
	key     model.MessageKey
	picture image.Image
	area    image.Rectangle
}

// swipeStep is how far apart the pictures of the row lie.
func swipeStep(gtx layout.Context, view image.Rectangle) float32 {
	return float32(view.Dx() + gtx.Dp(viewerSwipeGap))
}

// turn starts the motion from the current picture to the one by after it, or
// before it below zero. The one left stays as it was, enlarged or in the middle
// of its video, until it is out of sight.
func (t *viewerTouch) turn(by int) {
	apart := t.last.Sub(t.turned) >= viewerTurnApart
	t.turned = t.last
	shift := t.shift.X
	t.fingers, t.axis, t.moved = t.fingers[:0], swipeNone, false
	t.rest()
	near := by == 1 || by == -1
	if !apart || t.row == 0 || !near && t.shown.picture == nil {
		return
	}
	t.left = t.shown
	t.going, t.spring = true, playerSpring{last: t.last}
	if near {
		t.begin = f32.Pt(max(-2*t.row, min(2*t.row, shift+float32(by)*t.row)), 0)
		t.shift = t.begin
	} else {
		t.fading = true
	}
}

// settle has the row, let go at speed pixels a second, come to its place from
// where it is.
func (t *viewerTouch) settle(speed float32) {
	if t.shift == (f32.Point{}) {
		return
	}
	t.going, t.begin, t.spring = true, t.shift, playerSpring{last: t.last}
	if t.begin.X != 0 {
		// Of the way left; away from its place, it stops first.
		t.spring.velocity = float64(max(0, min(12, -speed/t.begin.X)))
	}
}

// rest puts the current picture in its place.
func (t *viewerTouch) rest() {
	t.going, t.fading, t.way = false, false, 1
	t.shift, t.begin, t.left = f32.Point{}, f32.Point{}, viewerShown{}
}

// step moves the picture on its way, unless a finger holds it. row is how far
// apart the pictures of the row lie.
func (t *viewerTouch) step(gtx layout.Context, animate bool, row float32) {
	t.row = row
	if t.axis != swipeNone {
		t.going, t.fading = false, false
		return
	}
	if !t.going {
		return
	}
	t.way = 1
	if animate {
		t.way = max(0, t.spring.value(gtx, true, false))
	}
	if t.way >= 1 {
		t.rest()
		return
	}
	t.shift = t.begin.Mul(1 - t.way)
}

// fadeLayer has what is drawn until the pop shown by alpha, a little smaller
// the fainter it is, around the middle of view.
func fadeLayer(gtx layout.Context, view image.Rectangle, alpha float32) (pop func()) {
	center := layout.FPt(view.Min.Add(view.Max)).Mul(.5)
	scale := viewerFadeScale + (1-viewerFadeScale)*alpha
	opacity := paint.PushOpacity(gtx.Ops, alpha)
	scaled := op.Affine(f32.Affine2D{}.Scale(center, f32.Pt(scale, scale))).Push(gtx.Ops)
	return func() { scaled.Pop(); opacity.Pop() }
}

// layoutLeft draws the picture that fades out as the current one fades in.
func (v *mediaViewer) layoutLeft(gtx layout.Context, view image.Rectangle) {
	t := &v.touch
	defer fadeLayer(gtx, view, 1-t.way)()
	defer clip.Rect(view).Push(gtx.Ops).Pop()
	size := t.left.area.Size()
	offset(gtx, t.left.area.Min, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		return widget.Image{Src: v.images.Op(t.left.picture), Fit: widget.Fill}.Layout(gtx)
	})
}

// layoutNeighbours draws the pictures beside the current one, items[i], that
// the swipe brought into view.
func (v *mediaViewer) layoutNeighbours(gtx layout.Context, items []model.Message, i int, stage, view image.Rectangle) {
	t := &v.touch
	if t.shift.X == 0 {
		return
	}
	defer clip.Rect(view).Push(gtx.Ops).Pop()
	step := swipeStep(gtx, view)
	// Two on a side: one swiped on before the row came to rest leaves two
	// in view.
	for _, d := range []int{-2, -1, 1, 2} {
		at := t.shift.X + float32(d)*step
		if i+d < 0 || i+d >= len(items) || abs32(at) >= float32(view.Dx()) {
			continue
		}
		item := items[i+d]
		shown := t.left
		if shown.key != item.Key || shown.picture == nil {
			shown = v.neighbour(gtx, item, stage, d == 1 || d == -1)
		}
		size := shown.area.Size()
		offset(gtx, shown.area.Min.Add(image.Pt(int(at), 0)), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(size)
			if shown.picture == nil {
				fillRect(gtx, token.NewMatColorFromHexRGB(0x1d2127), size)
			} else {
				widget.Image{Src: v.images.Op(shown.picture), Fit: widget.Fill}.Layout(gtx)
			}
			if item.Kind == model.MessageVideo {
				layoutPlayMark(gtx, size, 1)
			}
			return layout.Dimensions{Size: size}
		})
	}
}

// neighbour is the picture of item fitted into stage, the best there is by
// now; near is of one next to the current, which is decoded in full ahead.
func (v *mediaViewer) neighbour(gtx layout.Context, item model.Message, stage image.Rectangle, near bool) viewerShown {
	m, decodable := v.viewerTarget(item)
	shown := viewerShown{key: item.Key}
	if decodable && near {
		status := v.full.StatusFit(m, false, stage.Size(), false)
		if shown.picture = status.Frame; shown.picture == nil {
			shown.picture = v.standIn(gtx, m, stage)
		}
		if shown.picture == nil {
			shown.picture = status.Preview
		}
	} else if decodable {
		shown.picture = v.standIn(gtx, m, stage)
	}
	w, h := m.Media.Width, m.Media.Height
	if w <= 0 || h <= 0 {
		w, h = 4000, 3000
	}
	size := resample.Fit(w, h, stage.Size(), false)
	origin := stage.Min.Add(stage.Size().Sub(size).Div(2))
	shown.area = image.Rectangle{Min: origin, Max: origin.Add(size)}
	return shown
}

// standIn is what stands for the picture of m until it is decoded: half the
// stage in a smaller variant, decoded in a few milliseconds and usually cached
// by the chat tile, or else the thumbnail; nil for neither.
func (v *mediaViewer) standIn(gtx layout.Context, m model.Message, stage image.Rectangle) image.Image {
	half := stage.Size().Div(2)
	if mid := m.Media.Variant(half.X, half.Y); mid != m.Media {
		if im := v.mid.StatusFit(v.variant(m, mid), false, half, false).Frame; im != nil {
			return im
		}
	}
	if t := v.thumb(m, gtx.Dp(viewerThumb)); t != nil {
		return v.thumbs.StatusFit(*t, false, image.Pt(gtx.Dp(viewerThumb), gtx.Dp(viewerThumb)), true).Frame
	}
	return nil
}

// layoutPlayMark draws the mark of what a press plays in the middle of a
// picture of size.
func layoutPlayMark(gtx layout.Context, size image.Point, alpha float32) {
	d := min(gtx.Dp(64), size.X, size.Y)
	defer paint.PushOpacity(gtx.Ops, alpha).Pop()
	offset(gtx, size.Sub(image.Pt(d, d)).Div(2), func(gtx layout.Context) layout.Dimensions {
		paint.FillShape(gtx.Ops, color.NRGBA{A: 150}, clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
		inner := d * 3 / 4
		return offset(gtx, image.Pt((d-inner)/2, (d-inner)/2), func(gtx layout.Context) layout.Dimensions {
			return exact(gtx, image.Pt(inner, inner), func(gtx layout.Context) layout.Dimensions {
				return iconPlayFile(gtx, token.NewMatColorFromHexRGB(0xffffff))
			})
		})
	})
}
