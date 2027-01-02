// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"image"
	"image/color"
	"math"
	"time"

	"gio-mw/token"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/pagevideo"
)

// roundSize is the diameter of a video message, Telegram Desktop's
// maxVideoMessageSize.
const roundSize = unit.Dp(240)

// roundGrab is how far in from its edge a press on a video message that
// plays takes its ring, to move it, as Telegram Desktop's
// historyVideoMessageSeekGrabBand.
const roundGrab = unit.Dp(40)

// roundSeek is where a press on a video message is: on its ring, at, from 0
// to 1 clockwise from the top, while seeking; down while pressed.
type roundSeek struct {
	down, seeking, middle bool
	at                    float32
	// Hit testing uses the outline the user saw on the last frame.
	outline roundOutline
	center  f32.Point
	radius  float32
	// source is where the viewer opens it from; opened is set by the click
	// that did, for the frame that draws the circle to tell its picture.
	source viewerSource
	opened bool
}

// roundAngle measures turns clockwise from the top.
func roundAngle(d f32.Point) float32 {
	a := math.Atan2(float64(d.X), -float64(d.Y))
	if a < 0 {
		a += 2 * math.Pi
	}
	return float32(a / (2 * math.Pi))
}

// update takes the presses on the round of m: a click plays it, pauses it
// or goes on with it, and a press on the ring of one that plays, dragged
// round it, moves it there on release, as in Telegram Desktop. It returns
// what the player tells of m, and the progress to draw: the drag's, while
// there is one.
func (s *roundSeek) update(gtx layout.Context, p *chatPage, m model.Message, l localization.Catalog, inside bool) (audioState, float32) {
	state := p.audio.state(m)
	s.source.update(gtx, p.tileViewer)
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: s, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		from := e.Position.Sub(s.center)
		distance := float32(math.Hypot(float64(from.X), float64(from.Y)))
		angle := roundAngle(from)
		radius := s.outline.radius(s.radius, angle)
		switch e.Kind {
		case pointer.Press:
			if distance <= radius && e.Buttons == pointer.ButtonTertiary && p.openRounds != nil {
				s.middle = true
				p.list.CancelAutoscroll()
				continue
			}
			if distance > radius || !primaryPress(e) {
				continue
			}
			s.down = true
			s.seeking = inside && state.active && !state.loading && distance >= radius-float32(gtx.Dp(roundGrab))
			s.at = angle
			if s.seeking && e.Source == pointer.Touch {
				// The finger goes round the ring, and scrolls nothing.
				gtx.Execute(pointer.GrabCmd{Tag: s, ID: e.PointerID})
			}
		case pointer.Drag:
			if s.seeking {
				s.at = angle
			}
		case pointer.Release:
			switch {
			case s.middle:
				if distance <= radius && p.openRounds != nil {
					p.openRounds(m)
					s.opened = true
				}
			case !s.down:
			case m.Sending || p.openingOf(m) != nil:
				if _, ok := p.transferring(gtx, m); ok && distance <= radius {
					p.cancelTransfer(m)
				}
			case s.seeking:
				p.audio.toggle(p, m, s.at)
			case !inside:
				p.play(gtx, m, p.reportMedia, l)
			default:
				p.audio.toggle(p, m, -1)
			}
			s.down, s.seeking, s.middle = false, false, false
		case pointer.Cancel:
			s.down, s.seeking, s.middle = false, false, false
		}
	}
	state = p.audio.state(m)
	if state.playing || state.loading {
		// The ring and the time move while it plays.
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(50 * time.Millisecond)})
	}
	progress := state.progress
	if s.seeking {
		progress = s.at
	}
	return state, progress
}

// roundLayout draws a video message as Telegram Desktop does: a circle of
// its thumbnail, or of its pictures while it plays, with its sound; a ring
// around its edge of how much was seen, and its time on a plate under it.
// A click plays it or pauses it; one the client cannot play, or with the
// external player chosen for audio, opens in the external player.
func (p *chatPage) roundLayout(gtx layout.Context, r *messageRow, m model.Message, l localization.Catalog, animate bool) layout.Dimensions {
	inside := internalAudio(m) && (p.audioExternal == nil || !p.audioExternal())
	s := &r.audio.round
	state, progress := s.update(gtx, p, m, l, inside)
	// The circle lies roundPad inside its square, whose corners its plates
	// take: the time it was sent with seconds was over the circle's edge.
	pad := gtx.Dp(roundPad)
	d := max(1, min(gtx.Dp(roundSize), gtx.Constraints.Max.X-2*pad))
	size := image.Pt(d, d)
	s.outline = outlineAt(m.Media, state.frameAt, state.timescale)
	s.center, s.radius = f32.Pt(float32(d)/2, float32(d)/2), float32(d)/2
	square := image.Pt(d+2*pad, d+2*pad)
	circleAt := op.Offset(image.Pt(pad, pad)).Push(gtx.Ops)

	var im image.Image
	var hole pagevideo.Hole
	if state.active {
		im, hole = p.audio.roundPicture(m, gtx.Now, d)
	}
	var thumbErr error
	if (p.secret != nil && m.MediaSpoiler || m.TimedMedia()) && im == nil {
		im = p.media.PreviewOnly(m)
	} else if thumb := m.Media.Thumbnail; im == nil && thumb != nil {
		target := m
		target.Kind, target.Media = model.MessagePhoto, thumb
		p.media.SetAutomatic(m.ExpiredMedia())
		status := p.media.StatusFit(target, animate, size, true)
		p.media.SetAutomatic(false)
		im, thumbErr = status.Frame, status.Err
		if im == nil {
			im = status.Preview
		}
	}
	if thumbErr != nil && thumbErr != r.mediaTold && !errors.Is(thumbErr, model.ErrElsewhere) {
		p.toast.Show(mediaErrorText(thumbErr))
	}
	r.mediaTold = thumbErr

	colors := videoPlateColors(gtx)
	white := token.NewMatColorFromHexRGB(0xffffff)
	if s.opened {
		s.opened = false
		p.travelRound(gtx, &s.source, m, im, d, s.outline, p.viewerBounds, animate)
	}
	// The part seen, clockwise from the top, as Telegram Desktop's, with a
	// knob where it is while the ring is dragged.
	line, inset := float32(gtx.Dp(4)), float32(gtx.Dp(6))
	played := state.active && !state.loading
	p.roundFrame(gtx, size, s.outline, im, hole, false, func() {
		if played {
			roundProgress(gtx, s.outline, d, inset, line, progress)
		}
	}, s, l)
	s.source.track(gtx, p.tileViewer, size)
	if played && s.seeking {
		c := s.outline.point(s.center, s.radius, inset+line/2, progress).Round()
		knob := gtx.Dp(16)
		paint.FillShape(gtx.Ops, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, clip.Ellipse{Min: c.Sub(image.Pt(knob/2, knob/2)), Max: c.Add(image.Pt(knob/2, knob/2))}.Op(gtx.Ops))
	}
	if !state.playing {
		// Play, or a ring while the file downloads and opens.
		diameter := min(gtx.Dp(48), d)
		offset(gtx, image.Pt((d-diameter)/2, (d-diameter)/2), func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, color.NRGBA{A: 145}, clip.Ellipse{Max: image.Pt(diameter, diameter)}.Op(gtx.Ops))
			if upload, ok := p.transferring(gtx, m); ok {
				return r.ring.layout(gtx, diameter, true, transferShare(upload.Done, upload.Total), iconClear, white, animate)
			}
			if state.loading {
				return r.ring.layout(gtx, diameter, true, -1, iconClear, white, animate)
			}
			inset := diameter / 6
			offset(gtx, image.Pt(inset, inset), func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(diameter-2*inset, diameter-2*inset), func(gtx layout.Context) layout.Dimensions {
					return iconPlayFile(gtx, white)
				})
			})
			return layout.Dimensions{Size: image.Pt(diameter, diameter)}
		})
	}
	circleAt.Pop()
	// The time, and a dot while nobody saw it, on a plate in the square's
	// corner under the circle's left; the time it was sent is in the right
	// one (unwrappedBody).
	shown := m.Media.Duration
	if state.active && !state.loading {
		shown = state.elapsed
	}
	macro := op.Record(gtx.Ops)
	pgtx := gtx
	pgtx.Constraints.Min = image.Point{}
	plate := layout.Inset{Top: 2, Bottom: 2, Left: 7, Right: 7}.Layout(pgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, p.recordingTime(gtx, m, playTime(shown), l), token.TypestyleLabelMedium, colors.OnColor, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !m.MediaUnread {
					return layout.Dimensions{}
				}
				dot := gtx.Dp(6)
				size := image.Pt(gtx.Dp(5)+dot, dot)
				paint.FillShape(gtx.Ops, colors.OnColor.AsNRGBA(), clip.Ellipse{Min: image.Pt(size.X-dot, 0), Max: size}.Op(gtx.Ops))
				return layout.Dimensions{Size: size}
			}),
		)
	})
	call := macro.Stop()
	at := image.Pt(0, square.Y-plate.Size.Y)
	offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
		fillRounded(gtx, colors.Color.SetOpacity(0.55), plate.Size, plate.Size.Y/2)
		call.Add(gtx.Ops)
		return plate
	})
	return layout.Dimensions{Size: square}
}

// travelRound has the viewer, if video message m was just opened in it, come
// from its circle, d wide, which shows im.
func (p *chatPage) travelRound(gtx layout.Context, source *viewerSource, m model.Message, im image.Image, d int, outline roundOutline, view image.Rectangle, animate bool) {
	v := p.tileViewer
	if v == nil || !v.open || v.rounds == nil || v.current != m.Key.MessageID || v.chat != m.Key.ChatID {
		return
	}
	tile := viewerOpenTile{picture: im, shape: clip.UniformRRect(image.Rectangle{Max: image.Pt(d, d)}, d/2), fit: widget.Cover, position: layout.Center, round: true, outline: outline}
	v.travelFrom(gtx, source, tile, source.at, source.known, view, animate)
}

// roundPad is the space around a video message's circle in its square.
const roundPad unit.Dp = 8

// roundFrame draws the circle of a video message: im, and over it hole, where
// the page plays it; above is set for the player that floats over the history.
// over draws on the picture, cut to the same outline.
func (p *chatPage) roundFrame(gtx layout.Context, size image.Point, outline roundOutline, im image.Image, hole pagevideo.Hole, above bool, over func(), tag event.Tag, l localization.Catalog) {
	defer outline.mask(gtx.Ops, image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
	semantic.Button.Add(gtx.Ops)
	semantic.LabelOp(l.T("preview.round")).Add(gtx.Ops)
	paint.Fill(gtx.Ops, scheme(gtx).SurfaceContainerHigh.AsNRGBA())
	if im != nil {
		gtx.Constraints = layout.Exact(size)
		widget.Image{Src: p.images.Op(im), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
		// The canvas clip shapes the hole. A CSS circle on the video
		// underneath would also cut off the wider parts of a shaped mask.
		style := pagevideo.Style{Above: above}
		if outline == (roundOutline{}) {
			style.Radius = size.X / 2
		}
		hole.Draw(gtx, size, style)
	}
	over()
	event.Op(gtx.Ops, tag)
	pointer.CursorPointer.Add(gtx.Ops)
}

// roundProgress draws the part played along the outline. It goes inside the
// outline's own mask (roundFrame): a stroke is many short pieces, whose errors
// would show around the video message as streaks (roundOutline.path).
func roundProgress(gtx layout.Context, outline roundOutline, d int, inset, line, progress float32) {
	ink := color.NRGBA{R: 255, G: 255, B: 255, A: 184}
	if progress <= 0 {
		return
	}
	path := outline.path(gtx.Ops, image.Rect(0, 0, d, d), inset+line/2, progress)
	paint.FillShape(gtx.Ops, ink, clip.Stroke{Path: path, Width: line}.Op())
}
