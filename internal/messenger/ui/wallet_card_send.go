// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"gio-mw/wdk"
	"image"
	"math"

	"gio-mw/token"
	"gioui.org/io/semantic"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
)

type walletCardSendPlacement struct {
	bounds   image.Rectangle
	iconSize int
	rowInset int
}

func (c *walletCard) placeSend(gtx layout.Context, card, address image.Point, buttonSide int) walletCardSendPlacement {
	const largeButton = 56
	edge := gtx.Dp(walletCardRight)
	largeSide := min(gtx.Dp(largeButton), max(buttonSide, card.X-2*edge))
	var target float32
	if gtx.Dp(walletCardInset+12)+address.X+largeSide+edge > card.X {
		target = 1
	}
	c.sendPosition.Duration = token.DurationMedium2
	progress := c.sendPosition.Animate(gtx, target)
	interpolate := func(a, b int) int {
		return a + int(math.Round(float64(progress*float32(b-a))))
	}
	side := interpolate(largeSide, buttonSide)
	point := image.Pt(card.X-edge-side, interpolate(card.Y-edge-largeSide, edge))
	return walletCardSendPlacement{
		bounds:   image.Rectangle{Min: point, Max: point.Add(image.Pt(side, side))},
		iconSize: interpolate(min(gtx.Dp(1.5*walletCardIcon), largeSide), min(gtx.Dp(walletCardIcon), buttonSide)),
		// Make room at the right of the top row before the button reaches it.
		rowInset: int(math.Round(float64(min(1, 2*progress) * float32(side)))),
	}
}

func (c *walletCard) layoutSend(gtx layout.Context, l localization.Catalog, send *surface, side, iconSide int, enabled bool) layout.Dimensions {
	size := image.Pt(side, side)
	foreground := walletCardWhite
	if !enabled {
		foreground = foreground.SetOpacity(.45)
		// Disabled, the button takes no input, and is still there to
		// accessibility.
		return wdk.Semantic{Class: semantic.Button, Label: l.T("wallet.send")}.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, walletCardWhite.SetOpacity(.09), size, side/2)
			walletCardIconLayout(gtx, iconSend, foreground, side, iconSide)
			return layout.Dimensions{Size: size}
		})
	}
	return send.Layout(gtx, size, surfaceStyle{
		radius: side / 2, background: walletCardWhite.SetOpacity(.22), content: foreground,
		button: l.T("wallet.send"), tips: c.tips,
	}, func(gtx layout.Context) layout.Dimensions {
		return walletCardIconLayout(gtx, iconSend, foreground, side, iconSide)
	})
}
