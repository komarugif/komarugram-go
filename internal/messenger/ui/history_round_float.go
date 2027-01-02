// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"
	"math"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/scroll"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// The floating player borrows the playing message's decoder and clock.
// Its corner survives scrolling back to the row and playing another round.
type floatingRound struct {
	outline      roundOutline
	key          model.MessageKey
	left, bottom bool
	at, grab     image.Point
	pressed      pointer.Buttons
	id           pointer.ID
	dragging     bool
	clicked      time.Time
	x, y, shown  wdk.FloatTween
}

// Check the final viewport, not the rows whose layout ran: the list
// measures extra rows at both ends, and the composer covers its tail.
func (p *chatPage) roundVisible(key model.MessageKey, height int) bool {
	pos := p.list.Position
	first := pos.First - len(p.above)
	for i := max(0, first); i < min(len(p.messages), first+pos.Count); i++ {
		if p.messages[i].Key != key {
			continue
		}
		if p.heights == nil {
			return true
		}
		row := i + len(p.above)
		top := int(p.heights.Prefix(row)-p.heights.Prefix(pos.First)) - pos.Offset
		return top < height
	}
	return false
}

func (p *chatPage) layoutFloatingRound(gtx layout.Context, cover int, l localization.Catalog, animate bool) {
	f := &p.floatingRound
	m, state, _, ok := p.audio.current()
	size := gtx.Constraints.Max
	size.Y -= cover
	margin := gtx.Dp(12)
	d := min(gtx.Dp(128), min(size.X, size.Y)-2*margin)
	if !ok || m.Kind != model.MessageRound || state.loading || d <= 0 ||
		p.roundVisible(m.Key, size.Y) || p.audioExternal != nil && p.audioExternal() {
		if f.key != (model.MessageKey{}) {
			*f = floatingRound{left: f.left, bottom: f.bottom}
		}
		return
	}
	im, hole := p.audio.roundPicture(m, gtx.Now, d)
	if im == nil {
		return
	}
	if f.key != m.Key {
		*f = floatingRound{key: m.Key, left: f.left, bottom: f.bottom}
		f.shown.AnimateFor(gtx, wdk.AnimationMessageContent, 0)
	}
	if f.input(gtx, p, m, size, d) {
		return
	}
	target := image.Pt(size.X-margin-d, margin)
	if f.left {
		target.X = margin
	}
	if f.bottom {
		target.Y = size.Y - margin - d
	}
	if f.dragging {
		target = f.at
	}
	if f.dragging || !animate {
		f.x, f.y = wdk.FloatTween{}, wdk.FloatTween{}
	}
	f.at = image.Pt(int(f.x.AnimateFor(gtx, wdk.AnimationMessageContent, float32(target.X))), int(f.y.AnimateFor(gtx, wdk.AnimationMessageContent, float32(target.Y))))
	opacity := float32(1)
	if animate {
		f.shown.Duration = token.DurationShort4
		opacity = f.shown.AnimateFor(gtx, wdk.AnimationMessageContent, 1)
	}
	rect := image.Rectangle{Min: f.at, Max: f.at.Add(image.Pt(d, d))}
	area := image.Rectangle{Max: size}
	visible := rect.Intersect(area)
	opacity *= float32(min(visible.Dx(), visible.Dy())) / float32(d)
	defer clip.Rect(area).Push(gtx.Ops).Pop()
	if opacity < 1 {
		// Not a layer once it is all there: a video of the page's shows
		// through no layer.
		defer paint.PushOpacity(gtx.Ops, opacity).Pop()
	}
	outline := outlineAt(m.Media, state.frameAt, state.timescale)
	f.outline = outline
	if outline == (roundOutline{}) {
		drawShadow(gtx, rect, d/2, menuShadow)
	} else {
		paint.FillShape(gtx.Ops, color.NRGBA{A: 52}, outline.mask(gtx.Ops, rect.Add(image.Pt(0, gtx.Dp(2)))))
	}
	inRect(gtx, rect, func(gtx layout.Context) layout.Dimensions {
		defer clip.Rect{Max: rect.Size()}.Push(gtx.Ops).Pop()
		p.roundFrame(gtx, rect.Size(), outline, im, hole, true, func() {
			roundProgress(gtx, outline, d, float32(gtx.Dp(3)), float32(gtx.Dp(3)), state.progress)
		}, f, l)
		if f.dragging {
			pointer.CursorGrabbing.Add(gtx.Ops)
		}
		if !state.playing {
			layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return viewerIcon(gtx, false, iconPlayFile, min(d, gtx.Dp(40)))
			})
		}
		return layout.Dimensions{Size: rect.Size()}
	})
}

// input reports a dismissal or a jump back to the message.
func (f *floatingRound) input(gtx layout.Context, p *chatPage, m model.Message, size image.Point, d int) bool {
	origin := f.at
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: f, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll,
			ScrollY: pointer.ScrollRange{Min: math.MinInt32, Max: math.MaxInt32}})
		if !ok {
			return false
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		point := origin.Add(e.Position.Round())
		switch e.Kind {
		case pointer.Scroll:
			p.list.ScrollBy(gtx, scroll.Distance(gtx.Metric, e).Y)
			gtx.Execute(op.InvalidateCmd{})
		case pointer.Press:
			// Gio hit-tests a path by its bounds. Ignore the space outside
			// the visible frame, including the notch above a heart.
			half := float32(d) / 2
			delta := e.Position.Sub(f32.Pt(half, half))
			if math.Hypot(float64(delta.X), float64(delta.Y)) > float64(f.outline.radius(half, roundAngle(delta))) {
				continue
			}
			if e.Buttons != pointer.ButtonPrimary && e.Buttons != pointer.ButtonTertiary && e.Source != pointer.Touch {
				continue
			}
			f.id, f.grab, f.pressed = e.PointerID, e.Position.Round(), e.Buttons
			if e.Source == pointer.Touch {
				f.pressed = pointer.ButtonPrimary
			}
			p.list.CancelAutoscroll()
			gtx.Execute(pointer.GrabCmd{Tag: f, ID: f.id})
		case pointer.Drag:
			if f.pressed != pointer.ButtonPrimary || f.id != e.PointerID {
				continue
			}
			at := point.Sub(f.grab)
			delta := at.Sub(origin)
			if f.dragging || math.Hypot(float64(delta.X), float64(delta.Y)) > float64(gtx.Dp(6)) {
				f.at, f.dragging = at, true
			}
		case pointer.Release:
			if f.id != e.PointerID || f.pressed == 0 {
				continue
			}
			button := f.pressed
			f.pressed = 0
			switch {
			case f.dragging:
				f.dragging = false
				center := f.at.Add(image.Pt(d/2, d/2))
				if !center.In(image.Rectangle{Max: size}) {
					p.audio.stop()
					return true
				}
				f.left, f.bottom = center.X < size.X/2, center.Y >= size.Y/2
			case button == pointer.ButtonTertiary:
				if p.openRounds != nil {
					p.openRounds(m)
				}
			default:
				p.audio.toggle(p, m, -1)
				if gtx.Now.Sub(f.clicked) < gutterDoubleClick {
					if p.audio.shownIn() == p.chat {
						p.jumpPending = m.Key.MessageID
					} else if p.openAudio != nil {
						p.openAudio(m)
					}
					p.invalidate()
					return true
				}
				f.clicked = gtx.Now
			}
			gtx.Execute(op.InvalidateCmd{})
		case pointer.Cancel:
			f.dragging, f.pressed = false, 0
		}
	}
}
