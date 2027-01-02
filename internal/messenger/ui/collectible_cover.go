// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"time"

	"komarugram/internal/messenger/chattheme"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// Only the palette is persistent. Keep the two gradients for a crossfade
// on the dialog, releasing the previous one as soon as the fade finishes.
type collectibleBackground struct {
	colors   model.CollectibleBackdrop
	gradient paint.ImageOp
}

func newCollectibleBackground(colors *model.CollectibleBackdrop) *collectibleBackground {
	if colors == nil {
		// Telegram Desktop's default for a name with no custom colors.
		colors = &model.CollectibleBackdrop{CenterColor: 0x58b4c8, EdgeColor: 0x538bc2, PatternColor: 0x07609b, TextColor: 0xcde8fd}
	}
	return &collectibleBackground{colors: *colors}
}

// draw paints just the background, returning the subtitle color. Until
// the first lookup finishes a neutral surface keeps the white name legible.
func (b *collectibleBackground) draw(gtx layout.Context, size, center image.Point) token.MatColor {
	if b == nil {
		fillRect(gtx, token.LerpColor(scheme(gtx).Scrim, white, .16), size)
		return white.SetOpacity(.75)
	}
	small := image.Pt(max(1, size.X/4), max(1, size.Y/4))
	if b.gradient.Size() != small {
		b.gradient = paint.NewImageOp(coverGradient(small, center.Div(4), float64(small.X)*.36, chattheme.RGB(b.colors.CenterColor), chattheme.RGB(b.colors.EdgeColor)))
	}
	widget.Image{Src: b.gradient, Fit: widget.Fill}.Layout(withSize(gtx, size))
	collectiblePattern(gtx, size, token.NewMatColorFromHexRGB(b.colors.PatternColor))
	return token.NewMatColorFromHexRGB(b.colors.TextColor)
}

// On short windows leave room for the scrollable details and the copy button.
func (d *collectibleDialog) cover(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	size := gtx.Constraints.Max
	size.Y = min(gtx.Dp(200), max(gtx.Dp(128), size.Y-gtx.Dp(240)))
	center := image.Pt(size.X/2, size.Y/2+gtx.Dp(7))
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	var progress float32
	if d.next != nil {
		progress = d.fade.AnimateFor(gtx, wdk.AnimationDialog, 1)
		if progress == 1 {
			d.background, d.next = d.next, nil
		}
	}
	subtitle := d.background.draw(gtx, size, center)
	if d.next != nil && progress > 0 {
		layer := paint.PushOpacity(gtx.Ops, progress)
		subtitle = token.LerpColor(subtitle, d.next.draw(gtx, size, center), progress)
		layer.Pop()
	}
	d.coverName(gtx, center, animate && wdk.AnimationEnabled(gtx, wdk.AnimationGift))
	offset(gtx, image.Pt(0, center.Y+gtx.Dp(26)), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Pt(size.X, 0)
		return centeredLabel(gtx, l.T("info.collectible_subtitle"), token.TypestyleBodyMedium, subtitle, 1)
	})
	offset(gtx, image.Pt(size.X-gtx.Dp(96), 0), func(gtx layout.Context) layout.Dimensions {
		return navigationButtonColor(gtx, &d.more, iconMore, l.T("chat_menu.more"), white)
	})
	offset(gtx, image.Pt(size.X-gtx.Dp(48), 0), func(gtx layout.Context) layout.Dimensions {
		return navigationButtonColor(gtx, &d.close, iconClear, l.T("viewer.close"), white)
	})
	return layout.Dimensions{Size: size}
}

// Fit the entire mention as one line, leaving space for the six sparkles.
func (d *collectibleDialog) coverName(gtx layout.Context, center image.Point, animate bool) {
	mention := "@" + d.name
	ty := wdk.GetMaterialTheme(gtx).Typescale[token.TypestyleDisplaySmall]
	ty.Size, ty.LineHeight = 38, 46
	f := font.Font{Typeface: ty.Font, Weight: font.Medium}
	wide := gtx
	wide.Constraints.Max.X = 1 << 20
	macro := op.Record(gtx.Ops)
	dims := runLabel(wide, mention, f, ty, white)
	title := macro.Stop()
	room := max(1, gtx.Constraints.Max.X-gtx.Dp(62))
	scale := min(float32(1), float32(room)/float32(max(1, dims.Size.X)), float32(gtx.Dp(46))/float32(max(1, dims.Size.Y)))
	size := layout.FPt(dims.Size).Mul(scale).Round()
	at := center.Sub(size.Div(2))
	collectibleSparkles(gtx, at.X, at.X+size.X, center.Y, animate)
	pad := image.Pt(gtx.Dp(4), max(0, (gtx.Dp(40)-size.Y)/2))
	offset(gtx, at.Sub(pad), func(gtx layout.Context) layout.Dimensions {
		style := surfaceStyle{radius: gtx.Dp(8), content: white, button: mention}
		return d.header.Layout(gtx, size.Add(pad.Mul(2)), style, func(gtx layout.Context) layout.Dimensions {
			defer op.Offset(pad).Push(gtx.Ops).Pop()
			defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(scale, scale))).Push(gtx.Ops).Pop()
			title.Add(gtx.Ops)
			return dims
		})
	})
}

func collectibleSparkles(gtx layout.Context, left, right, center int, animate bool) {
	const period = 3 * time.Second
	if animate {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second / 30)})
	}
	for i, s := range [...]struct {
		edge            int
		x, y            unit.Dp
		radius, opacity float32
	}{
		{left, -12, 15, 2.25, .45}, {right, -31, -26, 3, .45},
		{left, -10, -7, 3, .85}, {right, 11, 7, 2.5, .85},
		{left, 12, -27, 2.25, .85}, {right, 13, -12, 2.25, .85},
	} {
		var dip float32
		if animate {
			phase := float64(gtx.Now.UnixNano()%int64(period))/float64(period) + float64(i)/6
			dip = float32(1-math.Cos(2*math.Pi*phase)) / 2
		}
		at := f32.Pt(float32(s.edge+gtx.Dp(s.x)), float32(center+gtx.Dp(s.y)))
		ink := white.SetOpacity(token.OpacityLevel(s.opacity * (1 - .7*dip)))
		radius := s.radius * gtx.Metric.PxPerDp * (1 - .5*dip)
		paint.FillShape(gtx.Ops, ink.AsNRGBA(), clip.Outline{Path: sparkle(gtx.Ops, at, radius)}.Op())
	}
}

// Fixed positions keep the pattern still as the dialog opens and resizes.
// The middle of the cover stays clear for the username.
func collectiblePattern(gtx layout.Context, size image.Point, ink token.MatColor) {
	for _, mark := range [...]struct {
		x, y    int
		side    unit.Dp
		opacity token.OpacityLevel
		icon    wdk.IconWidget
	}{
		{16, 59, 15, .35, collectiblePlane}, {67, 80, 13, .65, premiumCoverStar},
		{115, 57, 16, .6, collectibleCrown}, {182, 44, 23, .85, walletGem},
		{247, 57, 18, .75, collectiblePlane}, {299, 83, 16, .6, collectibleCrown},
		{27, 153, 19, .35, walletGem}, {63, 121, 16, .65, collectiblePlane},
		{83, 168, 16, .65, premiumCoverStar}, {127, 195, 17, .4, walletGem},
		{181, 178, 16, .5, collectiblePlane}, {240, 193, 14, .35, premiumCoverStar},
		{280, 169, 16, .65, collectibleCrown}, {301, 127, 23, .65, walletGem},
		{351, 153, 13, .35, premiumCoverStar},
	} {
		px := gtx.Dp(mark.side)
		at := image.Pt(size.X*mark.x/364-px/2, size.Y*mark.y/200-px/2)
		offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
			return mark.icon(withSize(gtx, image.Pt(px, px)), ink.SetOpacity(mark.opacity))
		})
	}
	for _, mark := range [...]image.Point{{45, 131}, {81, 58}, {121, 35}, {151, 22}, {243, 35}, {283, 58}, {319, 131}} {
		at := f32.Pt(float32(size.X*mark.X/364), float32(size.Y*mark.Y/200))
		paint.FillShape(gtx.Ops, ink.SetOpacity(.45).AsNRGBA(), clip.Outline{Path: sparkle(gtx.Ops, at, float32(gtx.Dp(3)))}.Op())
	}
}

func premiumCoverStar(gtx layout.Context, ink token.MatColor) layout.Dimensions {
	drawPremiumStar(gtx, ink, gtx.Constraints.Max.X)
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

func collectiblePlane(gtx layout.Context, ink token.MatColor) layout.Dimensions {
	return collectibleMark(gtx, ink, []f32.Point{
		f32.Pt(0, 10), f32.Pt(19, 2), f32.Pt(16, 18), f32.Pt(8, 12), f32.Pt(15, 6), f32.Pt(6, 11.5),
	})
}

func collectibleCrown(gtx layout.Context, ink token.MatColor) layout.Dimensions {
	return collectibleMark(gtx, ink, []f32.Point{
		f32.Pt(1, 6), f32.Pt(7, 10), f32.Pt(10, 2), f32.Pt(13, 10), f32.Pt(19, 6), f32.Pt(17, 17), f32.Pt(3, 17),
	})
}

func collectibleMark(gtx layout.Context, ink token.MatColor, points []f32.Point) layout.Dimensions {
	scale := float32(gtx.Constraints.Max.X) / 20
	var path clip.Path
	path.Begin(gtx.Ops)
	path.MoveTo(points[0].Mul(scale))
	for _, pt := range points[1:] {
		path.LineTo(pt.Mul(scale))
	}
	path.Close()
	paint.FillShape(gtx.Ops, ink.AsNRGBA(), clip.Outline{Path: path.End()}.Op())
	return layout.Dimensions{Size: gtx.Constraints.Max}
}
