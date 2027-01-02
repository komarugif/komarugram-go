// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/secretchat"
)

// The first-use prompt reuses the protection form. Completion only enables
// local protection. Starting or accepting a chat remains an explicit action.
func (v *securityView) secretSetupLayout(gtx layout.Context, l localization.Catalog, cancel layout.Widget) layout.Dimensions {
	form, buttons := v.setupParts(gtx, l, cancel)
	if buttons == nil {
		return layout.Dimensions{}
	}
	v.secretForm.Axis = layout.Vertical
	sc := scheme(gtx)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("security.local_title"), token.TypestyleTitleLarge, sc.Surface.OnColor, 0)
		}), vspace(12),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return v.secretForm.Layout(gtx, 2, func(gtx layout.Context, index int) layout.Dimensions {
				if index == 0 {
					return layout.Inset{Bottom: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.T("secret_chat.protect"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
					})
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, form...)
			})
		}), vspace(8), layout.Rigid(buttons))
}

// Draw directly from the current snapshot, with no cache of the comparison
// image and no widget keeping the code when the window locks. The text
// shaper of the window does keep the layout of the code until others take
// its place: it is a digest of the first key, which opens nothing.
func layoutSecretVerification(gtx layout.Context, l localization.Catalog, chat secretchat.Chat, locked bool) layout.Dimensions {
	if locked || chat.State != secretchat.Established || chat.Verification == (secretchat.Verification{}) {
		return layout.Dimensions{}
	}
	sc := scheme(gtx)
	return layout.UniformInset(20).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, l.T("secret_chat.key_title"), token.TypestyleTitleLarge, sc.Surface.OnColor, 0)
			}),
			vspace(20),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				im := chat.Verification.Image()
				cell := min(gtx.Dp(192), gtx.Constraints.Max.X, gtx.Constraints.Max.Y*2/5) / 12
				for y := range 12 {
					for x := range 12 {
						c := color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA)
						paint.FillShape(gtx.Ops, c, clip.Rect(image.Rect(x*cell, y*cell, (x+1)*cell, (y+1)*cell)).Op())
					}
				}
				return layout.Dimensions{Size: image.Pt(12*cell, 12*cell)}
			}),
			vspace(16),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				th := wdk.GetMaterialTheme(gtx)
				style := th.Typescale[token.TypestyleBodyMedium]
				ink := op.Record(gtx.Ops)
				paint.ColorOp{Color: sc.Surface.OnColor.AsNRGBA()}.Add(gtx.Ops)
				return (widget.Label{Alignment: text.Middle, LineHeight: style.LineHeight}).Layout(gtx, th.TextShaper,
					font.Font{Typeface: "Noto Sans Mono, Liberation Mono, Consolas, Menlo, monospace"}, style.Size, chat.Verification.Code(), ink.Stop())
			}),
			vspace(16),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, l.T("secret_chat.key_hint"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
			}))
	})
}
