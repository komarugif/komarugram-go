// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"
	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type transcriptView struct {
	toggle   surface
	expanded bool
}

// Consume a search jump once, so the user can collapse the result again.
func (p *chatPage) updateTranscript(gtx layout.Context, r *messageRow, m model.Message) {
	if r.transcript == nil {
		r.transcript = &transcriptView{}
	}
	if p.measuring || p.snapshotting {
		return
	}
	if p.tint.expandTranscript && p.tint.chat == p.chat && p.tint.id == m.Key.MessageID {
		p.tint.expandTranscript = false
		r.transcript.expanded = true
	}
	if r.transcript.toggle.Clicked(gtx) {
		r.transcript.expanded = !r.transcript.expanded
		gtx.Execute(op.InvalidateCmd{})
	}
}

// Reserve the button's width before laying out the waveform or video. The
// seek target must end before the button, even on a narrow phone.
func (v *transcriptView) withButton(gtx layout.Context, round, outgoing bool, l localization.Catalog, media layout.Widget) layout.Dimensions {
	size := image.Pt(gtx.Dp(28), gtx.Dp(22))
	gap := gtx.Dp(10)
	if round {
		size = image.Pt(gtx.Dp(31), gtx.Dp(31))
		gap = gtx.Dp(6)
	}
	reserved := size.X + gap
	inner := gtx
	inner.Constraints.Max.X = max(0, gtx.Constraints.Max.X-reserved)
	inner.Constraints.Min.X = 0
	shift := 0
	if round && outgoing {
		shift = reserved
	}
	dims := offset(inner, image.Pt(shift, 0), media)
	at := image.Pt(dims.Size.X+gap, 0)
	if round {
		at.Y = max(0, dims.Size.Y-size.Y-gtx.Dp(4))
		if outgoing {
			at.X = 0
		}
	}
	offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
		return v.button(gtx, size, round, outgoing, l)
	})
	dims.Size.X += reserved
	dims.Size.Y = max(dims.Size.Y, size.Y)
	return dims
}

func (v *transcriptView) button(gtx layout.Context, size image.Point, round, outgoing bool, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	ink := sc.Primary.Color
	opacity := token.OpacityLevel(.12)
	if outgoing {
		opacity = .18
	}
	style := surfaceStyle{radius: gtx.Dp(4), content: ink, background: ink.SetOpacity(opacity), button: l.T("history.transcript_show")}
	if round {
		style.radius = size.Y / 2
		colors := videoPlateColors(gtx)
		style.content = colors.OnColor
		style.background = colors.Color
	}
	if v.expanded {
		style.button = l.T("history.transcript_hide")
	}
	return v.toggle.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		if v.expanded {
			side := gtx.Dp(18)
			defer op.Offset(size.Sub(image.Pt(side, side)).Div(2)).Push(gtx.Ops).Pop()
			gtx.Constraints = layout.Exact(image.Pt(side, side))
			return iconToTop(gtx, style.content)
		}
		transcriptIcon(gtx, size, style.content)
		return layout.Dimensions{Size: size}
	})
}

// Draw the arrow and A as one mark, independent of fallback fonts and
// the user's text scale.
func transcriptIcon(gtx layout.Context, size image.Point, ink token.MatColor) {
	dp := gtx.Metric.PxPerDp
	point := func(x, y float32) f32.Point {
		return f32.Pt(float32(size.X)/2+x*dp, float32(size.Y)/2+y*dp)
	}
	var path clip.Path
	path.Begin(gtx.Ops)
	path.MoveTo(point(-9, 0))
	path.LineTo(point(-2, 0))
	path.MoveTo(point(-5, -3))
	path.LineTo(point(-2, 0))
	path.LineTo(point(-5, 3))
	path.MoveTo(point(1, 4))
	path.LineTo(point(4.5, -4))
	path.LineTo(point(5.5, -4))
	path.LineTo(point(9, 4))
	path.MoveTo(point(2.5, 1.5))
	path.LineTo(point(7.5, 1.5))
	paint.FillShape(gtx.Ops, ink.AsNRGBA(), clip.Stroke{Path: path.End(), Width: 1.75 * dp}.Op())
}

// A video message stays unwrapped. Give its text a legible background
// of its own over the chat wallpaper.
func roundTranscript(gtx layout.Context, m *model.Message) layout.Dimensions {
	sc := scheme(gtx)
	colors := sc.Surface
	if m.Outgoing {
		colors = sc.PrimaryContainer
	}
	gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(roundSize+2*roundPad))
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 6, Bottom: 6, Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return label(gtx, m.Transcript.Text, token.TypestyleBodyMedium, colors.OnColor, 0)
	})
	call := macro.Stop()
	fillRounded(gtx, colors.Color, dims.Size, gtx.Dp(12))
	call.Add(gtx.Ops)
	return dims
}
