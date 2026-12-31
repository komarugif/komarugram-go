// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/scroll"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// position is the fractional index at the centre of the window. During
// a drag it follows the pointer, then settles on the selected message.
type roundStrip struct {
	first           model.MessageID
	drag            stripDrag
	start, position float32
	motion          wdk.FloatTween
	loader          loadingIndicator
}

// Keep the same circle centred when an older page is prepended.
func (r *roundStrip) align(items []model.Message) {
	first := items[0].Key.MessageID
	if r.first != 0 && r.first != first {
		added := float32(indexOf(items, r.first))
		r.position += added
		r.start += added
		r.motion = wdk.FloatTween{}
	}
	r.first = first
}

// Recording and playback share the maximum active video diameter in dp.
const activeRoundSize = 480

type roundStripSize struct {
	large, small, gap int
}

func roundStripMetrics(gtx layout.Context) roundStripSize {
	size := gtx.Constraints.Max
	// Leave room for a caption and the player controls even before
	// playback starts, so the circle stays put when the controls appear.
	line := gtx.Sp(wdk.GetMaterialTheme(gtx).Typescale[token.TypestyleBodyLarge].LineHeight)
	below := gtx.Dp(videoPlate+12) + gtx.Dp(40) + line
	d := max(1, min(gtx.Dp(activeRoundSize), size.X*43/100, max(size.Y/3, size.Y-2*below)))
	return roundStripSize{large: d, small: max(1, d*2/5), gap: min(gtx.Dp(16), d/20)}
}

// As one circle shrinks its neighbour grows by the same amount. The
// centres move by half the diameter change to keep the gaps constant.
func (s roundStripSize) bounds(center image.Point, distance float32) image.Rectangle {
	extra := float32(s.large - s.small)
	near := max(-1, min(1, distance))
	x := distance*float32(s.small+s.gap) + near*extra/2
	d := s.small + int(math.Round(float64(extra)*(1-math.Abs(float64(near)))))
	at := center.Add(image.Pt(int(math.Round(float64(x)))-d/2, -d/2))
	return image.Rectangle{Min: at, Max: at.Add(image.Pt(d, d))}
}

func (r *roundStrip) area(gtx layout.Context, view image.Rectangle) {
	defer clip.Rect(view).Push(gtx.Ops).Pop()
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	if r.drag.dragging {
		pointer.CursorGrabbing.Add(gtx.Ops)
	}
	event.Op(gtx.Ops, &r.drag)
}

func (r *roundStrip) input(gtx layout.Context, v *mediaViewer, items []model.Message, i int) {
	s := roundStripMetrics(gtx)
	pitch := float32(s.large+s.small)/2 + float32(s.gap)
	both := pointer.ScrollRange{Min: math.MinInt32, Max: math.MaxInt32}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &r.drag, ScrollX: both, ScrollY: both,
			Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll,
		})
		if !ok {
			return
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		if e.Kind == pointer.Scroll {
			v.wheelItems(gtx, e, items, i, scroll.Distance(gtx.Metric, e))
			i = v.currentIndex(items)
			continue
		}
		dragging := r.drag.dragging
		dx := r.drag.move(gtx, e, true)
		if !dragging && r.drag.dragging {
			r.start = r.position
		}
		if dx != 0 {
			r.position = max(0, min(float32(len(items)-1), r.position+dx/pitch))
			r.motion = wdk.FloatTween{}
			r.motion.AnimateFor(gtx, wdk.AnimationViewer, r.position)
		}
		target := int(math.Round(float64(r.position)))
		if dragging && !r.drag.dragging && e.Kind == pointer.Release {
			// A short deliberate swipe also advances one item.
			delta := float64(r.position - r.start)
			if math.Abs(delta) >= .18 && target == int(math.Round(float64(r.start))) {
				target += int(math.Copysign(1, delta))
			}
		}
		if dragging || r.drag.dragging {
			i = max(0, min(len(items)-1, target))
			v.show(items, i, true)
			gtx.Execute(op.InvalidateCmd{})
		}
	}
}

// The active circle uses the viewer's video player and controls. Only
// neighbouring posters are drawn here, and only those on screen.
func (r *roundStrip) layout(gtx layout.Context, v *mediaViewer, items []model.Message, i int, animate bool, l localization.Catalog) image.Rectangle {
	if !r.drag.dragging {
		if !animate {
			r.motion = wdk.FloatTween{}
		}
		r.motion.Duration = token.DurationMedium2
		r.position = r.motion.AnimateFor(gtx, wdk.AnimationViewer, float32(i))
	}
	s := roundStripMetrics(gtx)
	center := gtx.Constraints.Max.Div(2)
	visible := center.X/(s.small+s.gap) + 2
	for j := max(0, int(r.position)-visible); j < min(len(items), int(r.position)+visible+1); j++ {
		if j == i {
			continue
		}
		rect := s.bounds(center, float32(j)-r.position)
		if rect.Max.X <= 0 || rect.Min.X >= gtx.Constraints.Max.X {
			continue
		}
		m := items[j]
		inRect(gtx, rect, func(gtx layout.Context) layout.Dimensions {
			size := rect.Size()
			defer outlineAt(m.Media, 0, 0).mask(gtx.Ops, image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
			st, im, loading := v.stripThumb(m, s.small)
			return clickTarget(gtx, &st.click, size.Y/2, func(gtx layout.Context) layout.Dimensions {
				title := m.SenderName
				if v.inline != nil {
					title, _, _ = inlineLabels(v.inline.composer.inline.rows[m.Key.MessageID-1].result, l)
				} else {
					title = v.title(m, items, j, l) + " " + title
				}
				semantic.Button.Add(gtx.Ops)
				semantic.LabelOp(l.T("inline.open") + " " + title).Add(gtx.Ops)
				if gtx.Enabled() {
					pointer.CursorPointer.Add(gtx.Ops)
				}
				fillRect(gtx, token.NewMatColorFromHexRGB(0x2a2f37), size)
				if im != nil {
					if !st.click.Hovered() {
						defer paint.PushOpacity(gtx.Ops, .75).Pop()
					}
					widget.Image{Src: v.images.Op(im), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
				} else {
					layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						if loading {
							return r.loader.sized(gtx, l, 32)
						}
						return viewerIcon(gtx, st.click.Hovered(), iconPlayFile, min(size.X, gtx.Dp(40)))
					})
				}
				return layout.Dimensions{Size: size}
			})
		})
	}
	return s.bounds(center, float32(i)-r.position)
}
