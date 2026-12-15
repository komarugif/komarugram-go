// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"strconv"

	"gio-mw/token"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// A gift in the history, as Telegram Desktop draws one under the service
// message that tells it (history_view_premium_gift.cpp in a ServiceBox,
// history_view_unique_gift.cpp): a card with the gift's picture playing,
// who it is from or for, what can be done with it, and a button that opens
// the gift's dialog, the profile's. A unique gift's card has its backdrop,
// its pattern and its attributes.

// giftCardWidth is Telegram Desktop's msgServiceStarGiftBoxWidth;
// giftCardArt, msgServiceStarGiftStickerSize; giftCardRadius,
// msgServiceGiftBoxRadius.
const (
	giftCardWidth  = 224
	giftCardArt    = 100
	giftCardRadius = 20
)

// giftCard is the state of a row's gift card: its button, and the pictures
// of its backdrop and pattern, made once.
type giftCard struct {
	view                       surface
	background                 image.Image
	patternSource, patternTint image.Image
}

// giftShown is m as the gift's dialog and its picture show it: its gift's
// picture as its media, of the service message's key, which renews it.
func giftShown(m model.Message) model.Message {
	shown := m
	shown.Kind, shown.Media = model.MessageSticker, m.Gift.Sticker
	if shown.SenderName == "" {
		shown.SenderName = m.Gift.SenderName
	}
	return shown
}

// layoutGiftMessage draws the service message of a gift and its card
// under it.
func (p *chatPage) layoutGiftMessage(gtx layout.Context, r *messageRow, m model.Message, l localization.Catalog, animate bool) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return servicePlate(gtx, p.serviceText(m, l), nil)
		}),
		vspace(6),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.giftCard(gtx, r, m, l, animate)
		}),
	)
}

// giftOutgoing tells a gift the account sent, as Telegram Desktop's
// outgoingGift: a unique gift made of one received is the receiver's.
func giftOutgoing(m model.Message) bool {
	if m.Gift.Upgrade {
		return !m.Outgoing
	}
	return m.Outgoing
}

// giftTitle is who the gift of m is from or for, as the card heads it.
func (p *chatPage) giftTitle(m model.Message, l localization.Catalog) string {
	g := m.Gift
	switch {
	case p.kind == model.KindSaved:
		return l.T("gift.history_saved")
	case giftOutgoing(m):
		return l.Format("gift.history_for", map[string]string{"user": p.title})
	}
	from := g.SenderName
	if from == "" {
		from = m.SenderName
	}
	if from == "" || g.SenderHidden {
		from = p.title
	}
	return l.Format("gift.history_from", map[string]string{"user": from})
}

// giftAbout is what the card of a gift that is not unique says, as
// Telegram Desktop's PremiumGift::subtitle words it.
func (p *chatPage) giftAbout(m model.Message, l localization.Catalog) string {
	g := m.Gift
	user := map[string]string{"user": p.title}
	switch {
	case g.Message != nil && g.Message.Text != "":
		return g.Message.Text
	case g.Refunded:
		return l.T("gift.history_refunded")
	case giftOutgoing(m) && g.UpgradePaid:
		return l.Format("gift.history_sent_upgradable", user)
	case giftOutgoing(m):
		return l.Count("gift.history_sent", int(g.ConvertStars), user)
	case g.UpgradePaid:
		return l.T("gift.history_upgradable")
	case !g.Converted && g.ConvertStars == 0 && g.Saved:
		return l.T("gift.history_can_remove")
	case !g.Converted && g.ConvertStars == 0:
		return l.T("gift.history_keep")
	case g.Converted:
		return l.Count("gift.history_converted", int(g.ConvertStars), nil)
	}
	return l.Count("gift.history_convert", int(g.ConvertStars), nil)
}

// giftCard draws the card of the gift of m.
func (p *chatPage) giftCard(gtx layout.Context, r *messageRow, m model.Message, l localization.Catalog, animate bool) layout.Dimensions {
	g := m.Gift
	if r.gift == nil {
		r.gift = &giftCard{}
	}
	card := r.gift
	if card.view.Clicked(gtx) && p.gift == nil {
		p.gift = newGiftDialog(giftShown(m))
	}
	sc := scheme(gtx)
	unique := g.Unique && g.HasBackdrop
	fg, bg := sc.SecondaryContainer.OnColor, sc.SecondaryContainer.Color
	if unique {
		fg = token.NewMatColorFromHexRGB(0xffffff)
	}
	width := min(gtx.Constraints.Max.X, gtx.Dp(giftCardWidth))
	gtx.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, gtx.Constraints.Max.Y)}
	rows := []layout.FlexChild{
		vspace(20),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			side := gtx.Dp(giftCardArt)
			return exact(gtx, image.Pt(side, side), func(gtx layout.Context) layout.Dimensions {
				if g.Sticker != nil {
					p.drawGiftArt(gtx, giftShown(m), card, animate, false)
				}
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		vspace(14),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centeredLabel(gtx, p.giftTitle(m, l), token.TypestyleTitleSmall, fg, 2)
		}),
		vspace(6),
	}
	if unique {
		name := g.Title + " #" + strconv.Itoa(g.Number)
		rows = append(rows,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, name, token.TypestyleLabelLarge, token.NewMatColorFromHexRGB(g.TextColor), 2)
			}),
			vspace(10),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return giftAttributes(gtx, g, l)
			}),
		)
		if g.Message != nil && g.Message.Text != "" {
			rows = append(rows, vspace(10), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, g.Message.Text, token.TypestyleBodySmall, fg, 0)
			}))
		}
	} else {
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centeredLabel(gtx, p.giftAbout(m, l), token.TypestyleBodySmall, fg, 0)
		}))
	}
	rows = append(rows, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		button := fg.SetOpacity(.14)
		if unique {
			button = token.NewMatColorFromHexRGB(g.PatternColor).SetOpacity(.75)
		}
		return giftViewButton(gtx, &card.view, l.T("gift.view"), fg, button)
	}), vspace(16))
	macro := op.Record(gtx.Ops)
	content := layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, rows...)
	})
	call := macro.Stop()
	size := image.Pt(width, content.Size.Y)
	defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(giftCardRadius)).Push(gtx.Ops).Pop()
	if unique {
		if card.background == nil {
			card.background = giftGradient(g)
		}
		paint := gtx
		paint.Constraints = layout.Exact(size)
		widget.Image{Src: p.images.Op(card.background), Fit: widget.Fill}.Layout(paint)
		p.giftPattern(gtx, card, m, size)
	} else {
		fillRect(gtx, bg, size)
	}
	call.Add(gtx.Ops)
	if g.Limited() {
		giftBadge(gtx, size, l.Format("gift.history_limited", map[string]string{"amount": strconv.Itoa(g.Total)}), fg)
	}
	return layout.Dimensions{Size: size}
}

// giftPattern scatters a unique gift's pattern over its card, tinted in
// its pattern's color, as the profile's gift card does.
func (p *chatPage) giftPattern(gtx layout.Context, card *giftCard, m model.Message, size image.Point) {
	g := m.Gift
	if g.Pattern == nil || p.media == nil || p.images == nil {
		return
	}
	pattern := model.Message{Key: m.Key, Kind: model.MessageSticker, Media: g.Pattern}
	st := p.media.StatusFit(pattern, false, image.Pt(64, 64), false)
	if st.Frame == nil {
		return
	}
	if card.patternSource != st.Frame {
		card.patternSource = st.Frame
		card.patternTint = tintGiftPattern(st.Frame, g.PatternColor)
	}
	side := gtx.Dp(26)
	for _, at := range [][2]float32{{.08, .05}, {.74, .04}, {.04, .22}, {.82, .22}, {.10, .40}, {.78, .40}} {
		box := gtx
		box.Constraints = layout.Exact(image.Pt(side, side))
		offset(box, image.Pt(int(at[0]*float32(size.X)), int(at[1]*float32(size.Y))), func(gtx layout.Context) layout.Dimensions {
			return widget.Image{Src: p.images.Op(card.patternTint), Fit: widget.Contain}.Layout(gtx)
		})
	}
}

// giftAttributes is a unique gift's table: its model, symbol and backdrop,
// named in its text color, as Telegram Desktop's AttributeTable.
func giftAttributes(gtx layout.Context, g *model.Gift, l localization.Catalog) layout.Dimensions {
	names := token.NewMatColorFromHexRGB(g.TextColor)
	values := token.NewMatColorFromHexRGB(0xffffff)
	rows := [][2]string{{l.T("gift.model"), g.Model}, {l.T("gift.symbol"), g.Symbol}, {l.T("gift.backdrop"), g.Backdrop}}
	gap := gtx.Dp(8)
	half := (gtx.Constraints.Max.X - gap) / 2
	var children []layout.FlexChild
	for i, row := range rows {
		if i > 0 {
			children = append(children, vspace(3))
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Constraints{Min: image.Pt(half, 0), Max: image.Pt(half, gtx.Constraints.Max.Y)}
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, row[0], token.TypestyleBodySmall, names, 1)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: image.Pt(gap, 0)} }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Constraints{Max: image.Pt(half, gtx.Constraints.Max.Y)}
					return label(gtx, row[1], token.TypestyleLabelMedium, values, 1)
				}),
			)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// giftViewButton is the card's button that opens the gift's dialog: a
// pill of Telegram Desktop's msgServiceGiftBoxButtonHeight.
func giftViewButton(gtx layout.Context, s *surface, text string, fg, bg token.MatColor) layout.Dimensions {
	height := gtx.Dp(30)
	gtx.Constraints.Min = image.Point{}
	macro := op.Record(gtx.Ops)
	words := label(gtx, text, token.TypestyleLabelLarge, fg, 1)
	call := macro.Stop()
	size := image.Pt(min(gtx.Constraints.Max.X, words.Size.X+height+gtx.Dp(2)), height)
	style := surfaceStyle{radius: height / 2, background: bg, content: fg, button: text}
	return s.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		offset(gtx, image.Pt((size.X-words.Size.X)/2, (size.Y-words.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return words
		})
		return layout.Dimensions{Size: size}
	})
}

// giftBadge is the ribbon across the card's top right corner that tells a
// limited gift, as Telegram Desktop's ValidateRotatedBadge.
func giftBadge(gtx layout.Context, size image.Point, text string, fg token.MatColor) {
	ribbon := image.Pt(gtx.Dp(96), gtx.Dp(18))
	rgtx := gtx
	rgtx.Constraints = layout.Exact(ribbon)
	offset(rgtx, image.Pt(size.X-gtx.Dp(66), -gtx.Dp(4)), func(gtx layout.Context) layout.Dimensions {
		defer op.Affine(f32.Affine2D{}.Rotate(f32.Point{}, math.Pi/4)).Push(gtx.Ops).Pop()
		fillRect(gtx, fg.SetOpacity(.18), ribbon)
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, text, token.TypestyleLabelSmall, fg, 1)
		})
	})
}
