// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
)

type transcriptView struct {
	toggle   surface
	expanded bool
}

// Only offer to expand a transcript if the actual shaped label was cut
// short. A word count would give different results across scripts and widths.
func (v *transcriptView) layout(gtx layout.Context, text string, l localization.Catalog, expand bool) layout.Dimensions {
	if v.toggle.Clicked(gtx) {
		v.expanded = !v.expanded
		gtx.Execute(op.InvalidateCmd{})
	}
	theme := wdk.GetMaterialTheme(gtx)
	style := theme.Typescale[token.TypestyleBodyMedium]
	material := op.Record(gtx.Ops)
	paint.ColorOp{Color: theme.Scheme.Surface.OnColor.AsNRGBA()}.Add(gtx.Ops)
	body := widget.Label{LineHeight: style.LineHeight, MaxLines: 2}
	key := "history.transcript_show"
	if v.expanded {
		body.MaxLines, key = 0, "history.transcript_hide"
	}
	dims, info := body.LayoutDetailed(gtx, theme.TextShaper, font.Font{Typeface: style.Font, Weight: style.Weight}, style.Size, text, material.Stop())
	if !v.expanded && info.Truncated == 0 {
		return dims
	}
	if expand && !v.expanded {
		v.expanded = true
		gtx.Execute(op.InvalidateCmd{})
	}
	y := dims.Size.Y + gtx.Dp(6)
	button := offset(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
		return tonalButton(gtx, &v.toggle, l.T(key), 0)
	})
	return layout.Dimensions{Size: image.Pt(max(dims.Size.X, button.Size.X), y+button.Size.Y)}
}
