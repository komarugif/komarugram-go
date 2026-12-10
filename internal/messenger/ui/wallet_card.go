// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"

	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
)

// walletCard is the balance card the Money section shows and the
// profile's balance pill flies out, as Telegram Desktop paints it
// (wallet_card_gradient.cpp): the gradient, the balance on it, the
// account's name and address, the wallet's state as a plate, and the
// actions at its corner, tilting under the pointer.

type walletCard struct {
	background walletCardBackground
	hover      walletCardHover
	// sendPosition is the send pill's flight to the card's corner.
	sendPosition wdk.FloatTween
	// tips shows the buttons' tooltips; the one who shows the card
	// owns it.
	tips *tooltips
}

// walletCardData is what one card shows.
type walletCardData struct {
	// address is the wallet's, balance its funds in nano.
	address string
	balance uint64
	// name is the account's, on the card.
	name string
	// private tells visual privacy hides the values.
	private bool
	// status draws the wallet's state as a plate, when it is not one
	// the account works on.
	status model.WalletStatus
	// ready tells the account is there to show: without it the card is
	// a skeleton.
	ready bool
	// stickers are the NFT/gift stickers placed on the card.
	stickers []model.WalletCardSticker
	media    *chatmedia.Manager
	images   *imageOps
}

// walletCardDraw names the buttons the card draws, which the one who
// shows the card owns and reads the clicks of; the ones left out are
// not drawn.
type walletCardDraw struct {
	// receive is the card's QR button: the Money section adds funds
	// with it, the profile's card view shows the QR code — receiveHint
	// tells which; explorer opens the address in a block explorer, and
	// copy copies it; copyBalance and copyAddress are the values on the
	// card as their copy targets.
	receive                  *surface
	receiveHint              string
	explorer, copy           *surface
	copyBalance, copyAddress *surface
	// send is the pill at the card's corner, of the Money section.
	send        *surface
	sendEnabled bool
	// actions is the corner buttons' and the send pill's opacity, 1
	// shown: the profile's card view fades them in with its flight.
	actions float32
}

// layout draws the card of data, its width the constraints' maximum
// and its height the card's own.
func (c *walletCard) layout(gtx layout.Context, l localization.Catalog, data walletCardData, draw walletCardDraw, frameSource input.Source) layout.Dimensions {
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(walletCardHeight))
	pose := c.hover.update(gtx, size, data.ready, frameSource)
	if data.ready {
		if gtx.Source.Enabled() {
			defer c.hover.listen(gtx, size)
		}
		defer pose.outline(gtx, size, gtx.Dp(walletCardRadius)).Pop()
		c.background.draw(gtx, size, pose)
		pose.drawShine(gtx, size)
		c.drawStickers(gtx, size, pose, data)
	} else {
		fillRounded(gtx, sc.SurfaceContainerHigh, size, gtx.Dp(walletCardRadius))
		defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
	}
	white := walletCardWhite
	edge, inset := gtx.Dp(walletCardRight), gtx.Dp(walletCardInset)
	addressY := gtx.Dp(walletCardAddressY)
	addressWidth := max(0, size.X-2*inset)
	var address walletAddressBlock
	var addressSize image.Point
	if data.ready {
		if data.private {
			addressSize = walletAddressCoverSize(gtx)
		} else {
			address = recordWalletAddress(gtx, data.address, white)
			addressSize = address.dims.Size
		}
	}
	corner := 0
	for _, button := range []*surface{draw.receive, draw.explorer, draw.copy} {
		if button != nil {
			corner++
		}
	}
	buttonSide := min(gtx.Dp(walletCardButton), max(1, (size.X-2*edge)/(corner+1)))
	iconSide := min(gtx.Dp(walletCardIcon), buttonSide)
	actionsX := max(0, size.X-edge-corner*buttonSide)
	balanceY := gtx.Dp(36)
	var send walletCardSendPlacement
	if data.ready && draw.send != nil {
		send = c.placeSend(gtx, size, addressSize, buttonSide)
		actionsX = max(0, actionsX-send.rowInset)
		if send.bounds.Min.Y < addressY+addressSize.Y+gtx.Dp(4) && send.bounds.Max.Y > addressY-gtx.Dp(4) {
			addressWidth = min(addressWidth, max(0, send.bounds.Min.X-inset-gtx.Dp(12)))
		}
		if actionsX < gtx.Dp(200) {
			balanceY = edge + buttonSide + gtx.Dp(4)
		}
	}
	layer := func(at image.Point, depth float32, draw layout.Widget) {
		defer op.Affine(pose.layer(gtx, at, depth)).Push(gtx.Ops).Pop()
		draw(gtx)
	}
	if data.ready {
		switch data.status {
		case model.WalletUninit:
			cardStatus(gtx, l.T("wallet.status_uninit"), white, actionsX)
		case model.WalletFrozen:
			cardStatus(gtx, l.T("wallet.status_frozen"), white, actionsX)
		}
	}
	if data.ready {
		layer(image.Pt(inset, balanceY), 4, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = 0
			right := actionsX - gtx.Dp(8)
			if balanceY >= edge+buttonSide {
				right = size.X - inset
			}
			gtx.Constraints.Max.X = max(0, right-inset)
			balance := func(gtx layout.Context) layout.Dimensions {
				return layoutWalletBalance(gtx, data.balance, data.private)
			}
			if draw.copyBalance != nil {
				value := balance
				balance = func(gtx layout.Context) layout.Dimensions {
					return c.copyValue(gtx, draw.copyBalance, l.T("wallet.balance_copy_hint"), value)
				}
			}
			return balance(gtx)
		})
	} else {
		layer(image.Pt(gtx.Dp(20), gtx.Dp(36)), 4, func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, white.SetOpacity(0.14), image.Pt(gtx.Dp(150), gtx.Dp(28)), gtx.Dp(14))
			return layout.Dimensions{}
		})
	}
	// The account's name and the address under it.
	if data.ready && data.name != "" {
		layer(image.Pt(gtx.Dp(20), gtx.Dp(92)), 3, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, data.name, token.TypestyleLabelLarge, white, 1)
		})
	} else if !data.ready {
		layer(image.Pt(gtx.Dp(20), gtx.Dp(92)), 3, func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, white.SetOpacity(0.10), image.Pt(gtx.Dp(120), gtx.Dp(18)), gtx.Dp(4))
			return layout.Dimensions{}
		})
	}
	if data.ready {
		layer(image.Pt(inset, addressY), 2, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = 0
			gtx.Constraints.Max.X = addressWidth
			drawAddress := func(gtx layout.Context) layout.Dimensions {
				if data.private {
					return layoutWalletAddressCover(gtx, white)
				}
				return address.Layout(gtx)
			}
			if draw.copyAddress != nil {
				value := drawAddress
				drawAddress = func(gtx layout.Context) layout.Dimensions {
					return c.copyValue(gtx, draw.copyAddress, l.T("wallet.receive_copy_hint"), value)
				}
			}
			return drawAddress(gtx)
		})
	} else {
		layer(image.Pt(gtx.Dp(20), gtx.Dp(118)), 2, func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, white.SetOpacity(0.10), image.Pt(gtx.Dp(220), gtx.Dp(16)), gtx.Dp(4))
			return layout.Dimensions{}
		})
	}
	if data.ready && draw.actions > 0 {
		// The actions fade in and out as one (the profile's card view).
		if draw.actions < 1 {
			defer paint.PushOpacity(gtx.Ops, draw.actions).Pop()
		}
		action := func(button *surface, icon wdk.IconWidget, hint string) {
			layer(image.Pt(actionsX, edge), 0, func(gtx layout.Context) layout.Dimensions {
				return c.button(gtx, button, icon, hint, buttonSide, iconSide)
			})
			actionsX += buttonSide
		}
		if draw.receive != nil {
			action(draw.receive, iconQRCode, draw.receiveHint)
		}
		if draw.explorer != nil {
			action(draw.explorer, iconOpenInNew, l.T("wallet.open_explorer"))
		}
		if draw.copy != nil {
			action(draw.copy, iconWalletCopy, l.T("wallet.receive_copy_hint"))
		}
		if draw.send != nil {
			layer(send.bounds.Min, 0, func(gtx layout.Context) layout.Dimensions {
				return c.layoutSend(gtx, l, draw.send, send.bounds.Dx(), send.iconSize, draw.sendEnabled)
			})
		}
	}
	return layout.Dimensions{Size: size}
}

// button draws one of the card's round corner buttons.
func (c *walletCard) button(gtx layout.Context, target *surface, icon wdk.IconWidget, hint string, side, iconSide int) layout.Dimensions {
	size := image.Pt(side, side)
	return target.Layout(gtx, size, surfaceStyle{
		radius: side / 2, content: walletCardWhite, button: hint, tips: c.tips,
	}, func(gtx layout.Context) layout.Dimensions {
		return walletCardIconLayout(gtx, icon, walletCardWhite, side, iconSide)
	})
}

// copyValue makes the drawn value the card's copy target.
func (c *walletCard) copyValue(gtx layout.Context, target *surface, hint string, value layout.Widget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := value(gtx)
	call := macro.Stop()
	return target.Layout(gtx, dims.Size, surfaceStyle{
		radius: gtx.Dp(4), content: walletCardWhite, button: hint, tips: c.tips,
	}, func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return dims
	})
}

// cardStatus draws the wallet's state as a plate on the card, at its
// top left.
func cardStatus(gtx layout.Context, text string, white token.MatColor, right int) {
	if right <= gtx.Dp(40) {
		return
	}
	offset(gtx, image.Pt(gtx.Dp(12), gtx.Dp(12)), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = 0
		gtx.Constraints.Max.X = right - gtx.Dp(12+20+6)
		macro := op.Record(gtx.Ops)
		dims := label(gtx, text, token.TypestyleLabelMedium, white, 1)
		textCall := macro.Stop()
		plate := image.Pt(dims.Size.X+gtx.Dp(20), dims.Size.Y+gtx.Dp(8))
		fillRounded(gtx, token.NewMatColorFromHexRGBA(0x33000000), plate, plate.Y/2)
		offset(gtx, image.Pt(gtx.Dp(10), (plate.Y-dims.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
			textCall.Add(gtx.Ops)
			return dims
		})
		return layout.Dimensions{Size: plate}
	})
}

// walletStickerChat is the synthetic chat ID namespace for wallet card
// stickers requested from chatmedia.
const walletStickerChat = 0x77A11e8

func (c *walletCard) drawStickers(gtx layout.Context, size image.Point, pose walletCardPose, data walletCardData) {
	if len(data.stickers) == 0 || data.media == nil || data.images == nil || size.X <= 0 || size.Y <= 0 {
		return
	}
	for i, s := range data.stickers {
		if s.Media == nil {
			continue
		}
		w := int(math.Round(s.W / 100 * float64(size.X)))
		h := int(math.Round(s.H / 100 * float64(size.Y)))
		if w <= 0 || h <= 0 {
			side := min(size.X, size.Y) * 35 / 100
			w, h = side, side
		}
		cx := s.X / 100 * float64(size.X)
		cy := s.Y / 100 * float64(size.Y)
		topLeft := image.Pt(int(math.Round(cx-float64(w)/2)), int(math.Round(cy-float64(h)/2)))

		msg := model.Message{
			Key:   model.MessageKey{ChatID: walletStickerChat, MessageID: model.MessageID(fnv32(s.Media.ID) + uint32(i))},
			Kind:  s.Kind,
			Media: s.Media,
		}
		st := data.media.StatusFit(msg, false, image.Pt(w, h), true)
		im := st.Frame
		if im == nil {
			im = st.Preview
		}
		if im == nil {
			continue
		}
		affine := pose.layer(gtx, topLeft, 2.5)
		if s.Rotation != 0 {
			rad := float32(s.Rotation * math.Pi / 180)
			center := f32.Pt(float32(w)/2, float32(h)/2)
			affine = affine.Mul(f32.Affine2D{}.Rotate(center, rad))
		}
		stack := op.Affine(affine).Push(gtx.Ops)
		box := gtx
		box.Constraints = layout.Exact(image.Pt(w, h))
		widget.Image{Src: data.images.Op(im), Fit: widget.Contain}.Layout(box)
		stack.Pop()
	}
}
