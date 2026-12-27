// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/messenger/model"
)

// A quote of a peer, as Telegram Desktop draws the reply to a message, a
// link preview and a shared contact (Ui::Text::FillQuotePaint): its
// background in the color the peer chose (peerColor), a bar of that color
// on its left, striped with the color's others, and the custom emoji the
// peer chose drawn faint over the background's right end
// (FillBackgroundEmoji).

// quoteLook is how a quote of a peer is drawn.
type quoteLook struct {
	// accent is the color of the name, the bar and the background;
	// stripes are the bar's other colors, none for one of the seven.
	accent  token.MatColor
	stripes []token.MatColor
	// pattern is the custom emoji of the background, 0 for none.
	pattern int64
}

// peerLook is the look of the quotes of peer: of the color it chose, when
// the store tells it, or of its id's, as Telegram Desktop's
// DecideColorIndex.
func (p *chatPage) peerLook(gtx layout.Context, peer int64) quoteLook {
	source, ok := p.source.(model.PeerColorSource)
	if !ok {
		return quoteLook{accent: senderColor(gtx, peer)}
	}
	c, ok := source.PeerColor(peer)
	if !ok {
		return quoteLook{accent: senderColor(gtx, peer)}
	}
	return colorQuote(gtx, c)
}
func colorQuote(gtx layout.Context, c model.PeerColor) quoteLook {
	look := quoteLook{pattern: c.Pattern}
	colors := c.Colors
	if token.IsDarkColorSet(scheme(gtx).Surface) && len(c.DarkColors) > 0 {
		colors = c.DarkColors
	}
	if len(colors) == 0 {
		look.accent = indexColor(gtx, c.Index)
		return look
	}
	look.accent = token.NewMatColorFromHexRGB(colors[0])
	for _, s := range colors[1:] {
		look.stripes = append(look.stripes, token.NewMatColorFromHexRGB(s))
	}
	return look
}

// inOutgoing is look in an outgoing bubble, which Telegram Desktop draws
// in the bubble's own color (context.outbg): its bar keeps its stripes, in
// shades of that color, and its pattern.
func (look quoteLook) inOutgoing(gtx layout.Context) quoteLook {
	accent := scheme(gtx).Primary.Color
	out := quoteLook{accent: accent, pattern: look.pattern}
	for i := range look.stripes {
		out.stripes = append(out.stripes, accent.SetOpacity(token.OpacityLevel(.55-.2*float32(i))))
	}
	return out
}

// peerAccent is the color of peer's name.
func (p *chatPage) peerAccent(gtx layout.Context, peer int64) token.MatColor {
	return p.peerLook(gtx, peer).accent
}

// indexColor is one of the seven colors, as senderColor makes it readable
// on the theme's surface.
func indexColor(gtx layout.Context, index int) token.MatColor {
	n := len(avatarColors)
	c := avatarColors[((index%n)+n)%n]
	if token.IsDarkColorSet(scheme(gtx).Surface) {
		return token.LerpColor(c, white, .25)
	}
	return token.LerpColor(c, token.NewMatColorFromHexRGB(0), .28)
}

// quoteBarWidth is the width of the bar on a quote's left.
const quoteBarWidth = 3

// drawQuote draws a quote's bar and pattern in an area of size, clipped to
// its corners by the caller; the background is the surface's, which takes
// the clicks: see quoteStyle.
func (p *chatPage) drawQuote(gtx layout.Context, size image.Point, look quoteLook) {
	bar := gtx.Dp(quoteBarWidth)
	if len(look.stripes) == 0 {
		fillRect(gtx, look.accent, image.Pt(bar, size.Y))
	} else {
		// Dashes of its colors, as Telegram Desktop's bar of two or three.
		colors := append([]token.MatColor{look.accent}, look.stripes...)
		dash := gtx.Dp(5)
		for y, i := 0, 0; y < size.Y; y, i = y+dash, i+1 {
			r := clip.Rect{Min: image.Pt(0, y), Max: image.Pt(bar, min(size.Y, y+dash))}.Push(gtx.Ops)
			paint.ColorOp{Color: colors[i%len(colors)].AsNRGBA()}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			r.Pop()
		}
	}
	p.drawQuotePattern(gtx, size, look)
}

// quotePattern are the places of the background's emoji, from the right
// edge and the top, in dp, their size of quotePatternSizes and opacity:
// Telegram Desktop's FillBackgroundEmoji of a quote that is no message's
// quote.
var quotePattern = [...]struct {
	x, y, size int
	opacity    float32
}{
	{28, 4, 2, .32}, {51, 15, 1, .32}, {64, -2, 0, .28}, {87, 11, 1, .24}, {125, -2, 2, .16},
	{28, 31, 1, .24}, {72, 33, 2, .2},
	{46, 52, 1, .24}, {24, 55, 2, .18},
}

// quotePatternSizes are the sides of the pattern's emoji, in dp.
var quotePatternSizes = [...]int{12, 16, 20}

// drawQuotePattern draws the custom emoji of look faint over the right of
// an area of size, in its accent, once it has loaded: its first picture,
// as Telegram Desktop draws it.
func (p *chatPage) drawQuotePattern(gtx layout.Context, size image.Point, look quoteLook) {
	if look.pattern == 0 || p.media == nil || p.images == nil {
		return
	}
	largest := gtx.Dp(20)
	frame := customEmoji(p.media, p.images, look.pattern, largest, false, look.accent.AsNRGBA())
	if frame == nil {
		return
	}
	tinted := p.images.Colored(frame, look.accent.AsNRGBA())
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	for _, at := range quotePattern {
		side := gtx.Dp(unit.Dp(quotePatternSizes[at.size]))
		y := gtx.Dp(unit.Dp(at.y))
		if y >= size.Y {
			continue
		}
		x := size.X - gtx.Dp(unit.Dp(at.x))
		box := gtx
		box.Constraints = layout.Exact(image.Pt(side, side))
		offset(box, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
			defer paint.PushOpacity(gtx.Ops, at.opacity).Pop()
			return widget.Image{Src: p.images.Op(tinted), Fit: widget.Contain}.Layout(gtx)
		})
	}
}

// quoteStyle is the surface of a quote: its background, faint in its
// accent, and its state layer.
func quoteStyle(radius int, look quoteLook, button string) surfaceStyle {
	return surfaceStyle{radius: radius, background: look.accent.SetOpacity(.12), content: look.accent, button: button}
}
