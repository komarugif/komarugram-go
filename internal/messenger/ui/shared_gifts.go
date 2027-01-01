// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"

	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/chattheme"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/resample"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/scroll"

	"gioui.org/f32"
	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
)

type giftRow struct {
	seen  uint64
	click widget.Clickable
	// menu takes the right clicks and held fingers that open the gift's
	// menu.
	menu                       byte
	hold                       menuPress
	background                 image.Image
	patternSource, patternTint image.Image
}
type giftDialog struct {
	message model.Message
	list    scroll.List
	close   surface
	retry   surface
	terms   widget.Clickable
	// blockchain opens a gift kept on the TON blockchain in an explorer.
	blockchain widget.Clickable
	artHover   gesture.Hover
	modal      modal
	// shown is the size of the dialog drawn last, over viewport.
	shown, viewport image.Point
	// told is the failure to load the gift told in the toast last.
	told error
	// manage shows, hides and pins the gift, of a profile the account
	// manages; nil elsewhere, as for a gift of the history. toggleShow is
	// the dialog's action, which shows or hides it, more the dots of its
	// menu (giftMenu).
	manage           *giftManage
	toggleShow, more surface
	// to is who got a gift the account sent, or the channel it is in, of
	// the history; peers, the clicks on the peers of the table, whose rows
	// drawn last are fields.
	to giftPeer
	// convert gives the gift back for its Stars (gift_convert.go).
	convert giftConvert
	peers   map[int64]*surface
	fields  []infoRow
	// offer sells the gift, one of the market (gift_market_listing.go).
	offer *giftOffer
}

// newGiftDialog opens the dialog of the gift of m.
func newGiftDialog(m model.Message) *giftDialog {
	d := &giftDialog{message: m, list: scroll.List{List: layout.List{Axis: layout.Vertical}}}
	d.modal.Open()
	return d
}

// openGift opens the dialog of the gift of m, which shows, hides and pins
// it where the account manages the profile's gifts (giftManager).
func (p *chatInfo) openGift(m model.Message) {
	p.gift = newGiftDialog(m)
	p.gift.manage = p.giftManager(m.Gift)
	p.gift.convert.manage = p.gift.manage
}

// giftChanged puts what became of g in the gifts shown: the gift itself,
// and where its pin changed, which are pinned, those first in their order,
// as Telegram lists them, and the cover, asked for again.
func (p *chatInfo) giftChanged(g model.Gift, pinned []model.Gift, pinChanged bool) {
	p.placeGifts(g, pinned, pinChanged)
	p.loadProfile()
	p.invalidate()
}

// placeGifts is giftChanged in the list alone, the cover left as it is.
func (p *chatInfo) placeGifts(g model.Gift, pinned []model.Gift, pinChanged bool) {
	var unpinned []string
	for i, m := range p.messages {
		if m.Gift == nil {
			continue
		}
		next := *m.Gift
		if next.SameSaved(g) {
			next = g
		}
		if pinChanged {
			next.PinnedToTop = slices.ContainsFunc(pinned, next.SameSaved)
			if m.Gift.PinnedToTop && !next.PinnedToTop {
				unpinned = append(unpinned, giftID(&next))
			}
		}
		p.messages[i].Gift = &next
	}
	if !pinChanged {
		return
	}
	rank := func(m model.Message) int {
		if m.Gift == nil {
			return len(pinned)
		}
		if i := slices.IndexFunc(pinned, m.Gift.SameSaved); i >= 0 {
			return i
		}
		return len(pinned)
	}
	slices.SortStableFunc(p.messages, func(a, b model.Message) int { return rank(a) - rank(b) })
	// A gift unpinned goes back to its place among the others, which
	// Telegram lists by the date they were saved, newest first (Telegram
	// Desktop's markUnpinned); past the gifts loaded, while more are to
	// load, it waits for its page.
	for _, id := range unpinned {
		i := slices.IndexFunc(p.messages, func(m model.Message) bool { return m.Gift != nil && giftID(m.Gift) == id })
		if i < 0 {
			continue
		}
		m := p.messages[i]
		p.messages = slices.Delete(p.messages, i, i+1)
		at := slices.IndexFunc(p.messages, func(o model.Message) bool {
			return o.Gift != nil && !o.Gift.PinnedToTop && !o.Date.After(m.Date)
		})
		if at < 0 {
			if p.more {
				continue
			}
			at = len(p.messages)
		}
		p.messages = slices.Insert(p.messages, at, m)
	}
}

func giftGradient(g *model.Gift) image.Image {
	im := image.NewRGBA(image.Rect(0, 0, 128, 128))
	a, b := chattheme.RGB(g.CenterColor), chattheme.RGB(g.EdgeColor)
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			t := min(1, math.Hypot(float64(x)-64, float64(y)-52)/88)
			im.SetRGBA(x, y, color.RGBA{uint8(float64(a.R)*(1-t) + float64(b.R)*t), uint8(float64(a.G)*(1-t) + float64(b.G)*t), uint8(float64(a.B)*(1-t) + float64(b.B)*t), 255})
		}
	}
	return im
}
func tintGiftPattern(im image.Image, rgb uint32) image.Image {
	b := im.Bounds()
	small := resample.Fit(b.Dx(), b.Dy(), image.Pt(64, 64), false)
	if b.Size() != small {
		im = resample.Resize(im, small.X, small.Y)
		b = im.Bounds()
	}
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	col := chattheme.RGB(rgb)
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			_, _, _, a := im.At(b.Min.X+x, b.Min.Y+y).RGBA()
			c := col
			c.A = uint8(a>>8) / 3
			out.SetNRGBA(x, y, c)
		}
	}
	return out
}

// drawGiftArt draws the picture of the gift of m, its Media, animated: of
// a profile's gift, or of one of the history (giftShown).
func (p *chatPage) drawGiftArt(gtx layout.Context, m model.Message, target any, animate, hovered bool) chatmedia.Status {
	size := gtx.Constraints.Max
	if m.Media == nil || p.media == nil || p.images == nil {
		return chatmedia.Status{}
	}
	// As Telegram Desktop plays gifts: up to 60 pictures a second.
	hover := mediaHover(gtx, target, animate && wdk.AnimationAllowed(gtx, wdk.AnimationGift), hovered)
	hover.FullRate, hover.VideoLoop = true, true
	st := p.media.StatusHover(m, size, false, hover)
	im := st.Frame
	if im == nil {
		im = st.Preview
	}
	if im != nil {
		widget.Image{Src: p.images.Op(im), Fit: widget.Contain}.Layout(gtx)
	} else if st.Loading {
		diameter := min(gtx.Dp(36), min(size.X, size.Y))
		offset(gtx, image.Pt((size.X-diameter)/2, (size.Y-diameter)/2), func(gtx layout.Context) layout.Dimensions {
			ring(gtx, diameter, 0, animate, wdk.AnimationAttachmentLoading)
			return layout.Dimensions{}
		})
	}
	return st
}

func (p *chatInfo) layoutGiftTarget(gtx layout.Context, target *widget.Clickable, draw layout.Widget) layout.Dimensions {
	if p.gift != nil || !gtx.Enabled() {
		// A covered target can lose its Leave event while input is disabled.
		// Register it again with fresh pointer state when it is visible.
		*target = widget.Clickable{}
		return draw(gtx.Disabled())
	}
	return clickTarget(gtx, target, gtx.Dp(12), func(gtx layout.Context) layout.Dimensions {
		pointer.CursorPointer.Add(gtx.Ops)
		return draw(gtx)
	})
}

// drawGiftCard draws the card of the gift of m over all of gtx, whose corners
// the caller rounds: its backdrop with the pattern, its picture, lift above
// the middle, and the ribbon with a unique one's number.
func (p *chatPage) drawGiftCard(gtx layout.Context, r *giftRow, m model.Message, hovered bool, lift int, animate bool) {
	g, size := m.Gift, gtx.Constraints.Max
	fg := scheme(gtx).Surface.OnColor
	if g.HasBackdrop {
		if r.background == nil {
			r.background = giftGradient(g)
		}
		widget.Image{Src: p.images.Op(r.background), Fit: widget.Fill}.Layout(gtx)
		fg = token.NewMatColorFromHexRGB(g.TextColor)
	} else {
		fillRounded(gtx, scheme(gtx).Surface.Color, size, gtx.Dp(12))
	}
	if g.Pattern != nil && g.HasBackdrop {
		pattern := model.Message{Key: m.Key, Kind: model.MessageSticker, Media: g.Pattern}
		st := p.media.StatusFit(pattern, false, image.Pt(64, 64), false)
		if st.Frame != nil {
			if r.patternSource != st.Frame {
				r.patternSource = st.Frame
				r.patternTint = tintGiftPattern(st.Frame, g.PatternColor)
			}
			for _, at := range [][2]float32{{.05, .08}, {.62, .02}, {.76, .38}, {.06, .56}, {.60, .74}} {
				box := gtx
				box.Constraints = layout.Exact(image.Pt(gtx.Dp(34), gtx.Dp(34)))
				offset(box, image.Pt(int(at[0]*float32(size.X)), int(at[1]*float32(size.Y))), func(gtx layout.Context) layout.Dimensions {
					return widget.Image{Src: p.images.Op(r.patternTint), Fit: widget.Contain}.Layout(gtx)
				})
			}
		}
	}

	art := max(1, min(size.X, size.Y)*65/100)
	box := gtx
	box.Constraints = layout.Exact(image.Pt(art, art))
	offset(box, image.Pt((size.X-art)/2, (size.Y-art)/2+gtx.Dp(4)-lift), func(gtx layout.Context) layout.Dimensions {
		p.drawGiftArt(gtx, m, r, animate, hovered)
		return layout.Dimensions{Size: gtx.Constraints.Max}
	})
	if g.Unique {
		ribbon := image.Pt(gtx.Dp(76), gtx.Dp(18))
		rgtx := gtx
		rgtx.Constraints = layout.Exact(ribbon)
		offset(rgtx, image.Pt(size.X-gtx.Dp(51), -gtx.Dp(8)), func(gtx layout.Context) layout.Dimensions {
			defer op.Affine(f32.Affine2D{}.Rotate(f32.Point{}, math.Pi/4)).Push(gtx.Ops).Pop()
			fillRect(gtx, fg.SetOpacity(.15), ribbon)
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, "#"+strconv.Itoa(g.Number), token.TypestyleLabelSmall, fg, 1)
			})
		})
	}
}

func (p *chatInfo) giftCard(gtx layout.Context, m model.Message, l localization.Catalog, animate bool) layout.Dimensions {
	g := m.Gift
	if g == nil {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	r := p.giftRows[m.Key]
	if r == nil {
		r = &giftRow{}
		p.giftRows[m.Key] = r
	}
	r.seen = p.giftGeneration
	if p.gift == nil && r.click.Clicked(gtx) {
		p.openGift(m)
	}
	dims := p.layoutGiftTarget(gtx, &r.click, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Max
		bounds := image.Rectangle{Max: size}
		defer clip.UniformRRect(bounds, gtx.Dp(12)).Push(gtx.Ops).Pop()
		semantic.LabelOp(g.Title).Add(gtx.Ops)
		// The card is recorded, for its marks to blur what is under them.
		card := op.Record(gtx.Ops)
		p.renderer.drawGiftCard(gtx, r, m, r.click.Hovered(), 0, animate)

		// The sender's avatar sits above the art and background, inside the
		// top left corner, of a gift that is not unique: a unique one is its
		// owner's, whom its dialog names.
		if !g.Unique {
			avatarSize := unit.Dp(32)
			av := gtx
			av.Constraints = layout.Exact(image.Pt(gtx.Dp(avatarSize+4), gtx.Dp(avatarSize+4)))
			offset(av, image.Pt(gtx.Dp(4), gtx.Dp(4)), func(gtx layout.Context) layout.Dimensions {
				fillRounded(gtx, scheme(gtx).Surface.Color, gtx.Constraints.Max, gtx.Dp(avatarSize/2+2))
				return layout.UniformInset(2).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if g.SenderID != 0 && (!g.SenderHidden || p.own != nil || p.profile.ManageUsernames) && p.drawAvatar != nil {
						return p.drawAvatar(gtx, g.SenderID, model.KindUser, g.SenderName, avatarSize)
					}
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(32), gtx.Dp(32)))
						return iconPersonal(gtx, scheme(gtx).SurfaceVariant.OnColor)
					})
				})
			})
		}
		call := card.Stop()
		call.Add(gtx.Ops)
		giftMarks(gtx, g, size, call)
		return layout.Dimensions{Size: size}
	})
	p.giftCardInput(gtx, r, g, dims.Size)
	return dims
}

// giftMarks draws over a gift's card the marks Telegram Desktop draws: a
// crossed eye in the middle of one hidden from the profile, which its
// owner still sees, and the pin of one pinned to the top, in the corner a
// unique gift's ribbon leaves. Each is white on a round plate of the card
// under it, blurred and darkened, as Telegram Desktop's plate of the
// hidden mark takes the color of the gift under it (StickerPremiumMark):
// the mark reads on any gift, and the plate does not cover it in black.
func giftMarks(gtx layout.Context, g *model.Gift, size image.Point, card op.CallOp) {
	white := token.NewMatColorFromHexRGB(0xffffff)
	base := scheme(gtx).Surface.Color.AsNRGBA()
	mark := func(at image.Point, side, icon int, draw wdk.IconWidget) {
		box := gtx
		box.Constraints = layout.Exact(image.Pt(side, side))
		offset(box, at, func(gtx layout.Context) layout.Dimensions {
			plate := image.Pt(side, side)
			func() {
				defer clip.Ellipse{Max: plate}.Push(gtx.Ops).Pop()
				layoutBackdropOver(gtx, plate, at, card, base)
				fillRect(gtx, token.NewMatColorFromHexRGBA(0x0000005c), plate)
			}()
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(image.Pt(icon, icon))
				return draw(gtx, white)
			})
		})
	}
	if g.Unsaved {
		side := min(gtx.Dp(34), min(size.X, size.Y)/3)
		mark(image.Pt((size.X-side)/2, (size.Y-side)/2), side, side*58/100, iconVisibilityOff)
		return
	}
	if g.PinnedToTop {
		side := gtx.Dp(24)
		at := image.Pt(size.X-side-gtx.Dp(6), gtx.Dp(6))
		if g.Unique {
			at = image.Pt(gtx.Dp(8), gtx.Dp(8))
		}
		mark(at, side, gtx.Dp(14), iconPinChat)
	}
}
func (p *chatInfo) giftsGrid(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	// The grid's sides are inside the list, whose scrollbar is at the edge.
	side := p.margin + gtx.Dp(16)
	return layout.Inset{Top: 4, Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gap := gtx.Dp(12)
		width := max(0, gtx.Constraints.Max.X-2*side)
		cols := max(1, width/max(1, gtx.Dp(170)))
		rows := (len(p.messages) + cols - 1) / cols
		w := max(1, (width-gap*(cols-1))/cols)
		h := w
		// slot is where the card at place k of the list is, from the top
		// of the grid.
		slot := func(k int) image.Rectangle {
			at := image.Pt(side+k%cols*(w+gap), gap+k/cols*(h+gap))
			return image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}
		}
		// The gifts pinned go in another order by a drag (gift_reorder.go).
		pinned := p.updateGiftDrag(gtx, image.Pt(w, h))
		shown := p.giftDrag.shown(p.messages, pinned)
		dims := p.list.Layout(gtx, rows+1, func(gtx layout.Context, i int) layout.Dimensions {
			if i == rows {
				return p.inColumn(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 12, Bottom: 12, Left: 28, Right: 28}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return p.status(gtx, l) })
				})
			}
			top := i * (h + gap)
			// The card taken is drawn over the others of its row.
			taken := -1
			card := func(k int) {
				m := shown[k]
				at := slot(k).Min
				if k < len(pinned) {
					// A gift pinned slides into the place a drag gives it.
					at = p.giftDrag.position(gtx, giftID(m.Gift), at)
				}
				box := gtx
				box.Constraints = layout.Exact(image.Pt(w, h))
				offset(box, at.Sub(image.Pt(0, top)), func(gtx layout.Context) layout.Dimensions { return p.giftCard(gtx, m, l, animate) })
			}
			for j := 0; j < cols && i*cols+j < len(shown); j++ {
				k := i*cols + j
				if k < len(pinned) && giftID(shown[k].Gift) == p.giftDrag.drag.pressed {
					taken = k
					continue
				}
				card(k)
			}
			if taken >= 0 {
				card(taken)
			}
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, h+gap)}
		})
		p.giftDragAreas(gtx, pinned, slot, h+gap)
		if p.more && !p.loading && p.problem == nil && p.list.Position.First+p.list.Position.Count >= rows-2 {
			p.load(false)
		}
		return dims
	})
}
func (p *chatInfo) updateGiftDialog(gtx layout.Context) {
	if p.gift != nil && p.gift.more.Clicked(gtx) {
		p.openGiftMenu(gtx, p.gift.message.Gift, true)
	}
	if p.gift != nil && p.gift.update(gtx, p.renderer) {
		p.gift = nil
	}
}

// update takes the dialog's input, over page; true when it has closed.
// It is retired before what is under it is laid out, so that their
// pointer handlers are ready on the frame the scrim disappears.
func (d *giftDialog) update(gtx layout.Context, page *chatPage) bool {
	if d.close.Clicked(gtx) {
		d.modal.Close()
	}
	if d.terms.Clicked(gtx) {
		// Telegram Desktop's lng_credits_box_out_about_link.
		page.askLink("https://telegram.org/tos/stars")
	}
	if d.blockchain.Clicked(gtx) && d.message.Gift != nil {
		if address := d.message.Gift.BlockchainAddress(); address != "" {
			// Telegram Desktop's TonExplorerUrl, by default.
			page.askLink("https://tonviewer.com/" + address)
		}
	}
	if d.retry.Clicked(gtx) && page.media != nil {
		page.media.Retry(d.message)
	}
	d.updateManage(gtx, page)
	d.updatePeers(gtx, page, d.fields)
	d.updateConvert(gtx, page)
	d.modal.Update(gtx, page.link != "" || d.convert.modal.Shown())
	if d.modal.closing {
		d.modal.advanceVisibility(gtx)
		return !d.modal.Shown()
	}
	return false
}

// giftDialogMax is the most room the dialog of a gift takes of viewport: it is
// as high as what it shows, which scrolls past that.
func giftDialogMax(gtx layout.Context, viewport image.Point) image.Point {
	return image.Pt(min(viewport.X, gtx.Dp(500)), min(viewport.Y, gtx.Dp(710)))
}

// covers is the size of the dialog over viewport, for what is under it not to
// be drawn there; false while its height changes, or is not known yet.
func (d *giftDialog) covers(viewport image.Point) (image.Point, bool) {
	h := &d.modal.height
	return d.shown, d.modal.Entered() && d.viewport == viewport && h.initialized && h.value == h.target
}

// layoutGiftUnderlay draws only the parts of the info that an opaque gift
// dialog leaves visible. The full view is laid out once so its list keeps
// the same viewport. Rectangular clips avoid a stencil mask on the grid.
func (p *chatInfo) layoutGiftUnderlay(gtx layout.Context, viewport image.Point, l localization.Catalog, animate bool) layout.Dimensions {
	if p.gift == nil || scheme(gtx).Surface.Color.A != 255 {
		return p.layoutBody(gtx, l, animate)
	}
	giftSize, still := p.gift.covers(viewport)
	if !still {
		return p.layoutBody(gtx, l, animate)
	}
	size := gtx.Constraints.Max
	at := viewport.Sub(giftSize).Div(2).Sub(viewport.Sub(size).Div(2))
	// Keep the rounded corners and an extra pixel for edge antialiasing.
	bounds := image.Rectangle{Max: size}
	covered := image.Rectangle{Min: at, Max: at.Add(giftSize)}.Inset(gtx.Dp(modalRadius) + 1).Intersect(bounds)
	if covered.Empty() {
		return p.layoutBody(gtx, l, animate)
	}
	record := op.Record(gtx.Ops)
	dims := p.layoutBody(gtx, l, animate)
	call := record.Stop()
	for _, r := range [...]image.Rectangle{
		image.Rect(0, 0, size.X, covered.Min.Y),
		image.Rect(0, covered.Max.Y, size.X, size.Y),
		image.Rect(0, covered.Min.Y, covered.Min.X, covered.Max.Y),
		image.Rect(covered.Max.X, covered.Min.Y, size.X, covered.Max.Y),
	} {
		if !r.Empty() {
			visible := clip.Rect(r).Push(gtx.Ops)
			call.Add(gtx.Ops)
			visible.Pop()
		}
	}
	return dims
}

func (p *chatInfo) layoutGiftDialog(gtx layout.Context, l localization.Catalog, animate bool) {
	if d := p.gift; d != nil && !d.layout(gtx, p.renderer, l, animate) && p.gift == d {
		p.gift = nil
	}
}

// layout draws the dialog over page; false once it is gone.
func (d *giftDialog) layout(gtx layout.Context, page *chatPage, l localization.Catalog, animate bool) bool {
	covered := page.link != "" || d.convert.modal.Shown()
	shown := d.modal.Layout(gtx, covered, func(gtx layout.Context) layout.Dimensions {
		viewport := gtx.Constraints.Max
		size := giftDialogMax(gtx, viewport)
		gtx.Constraints = layout.Constraints{Min: image.Pt(size.X, 0), Max: size}
		dims := d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions { return d.contents(gtx, page, l, animate) }, 0)
		if d.viewport != viewport || d.shown != dims.Size {
			d.viewport, d.shown = viewport, dims.Size
			// What is under the dialog was drawn around it as it was.
			gtx.Execute(op.InvalidateCmd{})
		}
		return dims
	})
	d.layoutConvert(gtx, l)
	return shown
}

// contents are the title and its buttons, the details, which scroll where
// there is no room for all of them, and the action.
func (d *giftDialog) contents(gtx layout.Context, page *chatPage, l localization.Catalog, animate bool) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 16, Right: 8, Top: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.T("gift.title"), token.TypestyleTitleLarge, scheme(gtx).Surface.OnColor, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						// The gift's menu, as Telegram Desktop's dots of a
						// unique gift, while it has items.
						if d.manage == nil || len(giftMenuActions(*d.message.Gift, false)) == 0 {
							return layout.Dimensions{}
						}
						return navigationButton(gtx, &d.more, iconMore, l.T("chat_menu.more"))
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return navigationButton(gtx, &d.close, iconClear, l.T("viewer.close"))
					}),
				)
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			return d.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions { return d.details(gtx, page, l, animate) })
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return d.layoutAction(gtx, l) }),
	)
}

func (d *giftDialog) details(gtx layout.Context, p *chatPage, l localization.Catalog, animate bool) layout.Dimensions {
	m := d.message
	g := m.Gift
	if g == nil {
		return layout.Dimensions{}
	}
	return layout.Inset{Left: 24, Right: 24, Bottom: 24}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		var art chatmedia.Status
		rows := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				n := min(gtx.Constraints.Max.X, gtx.Dp(224))
				gtx.Constraints = layout.Exact(image.Pt(n, n))
				hovered := d.artHover.Update(gtx.Source)
				defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
				defer pointer.PassOp{}.Push(gtx.Ops).Pop()
				d.artHover.Add(gtx.Ops)
				art = p.drawGiftArt(gtx, m, d, animate, hovered)
				if art.PlayingFullRate {
					// Keep the display's frame loop running during fast
					// playback. Waiting for the media tick before requesting
					// a frame can miss the next refresh.
					gtx.Execute(op.InvalidateCmd{})
				}
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, g.Title, token.TypestyleHeadlineSmall, scheme(gtx).Surface.OnColor, 2)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if g.Unique {
					return centeredLabel(gtx, l.Format("gift.number", map[string]string{"index": strconv.Itoa(g.Number)}), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 2)
				}
				return layout.Dimensions{}
			}), vspace(16)}
		// The words its sender sent with it.
		if g.Message != nil && strings.TrimSpace(g.Message.Text) != "" {
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, g.Message.Text, token.TypestyleBodyMedium, scheme(gtx).Surface.OnColor, 0)
				})
			}))
		}
		if g.OnBlockchain() {
			// As Telegram Desktop's addGiftLinkTON.
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return clickTarget(gtx, &d.blockchain, gtx.Dp(4), func(gtx layout.Context) layout.Dimensions {
						pointer.CursorPointer.Add(gtx.Ops)
						link := l.Format("gift.blockchain_link", map[string]string{"arrow": "›"})
						text := l.Format("gift.blockchain", map[string]string{"link": link})
						return centeredLabel(gtx, text, token.TypestyleBodySmall, scheme(gtx).Primary.Color, 2)
					})
				})
			}))
		}
		fields := giftFields(m, d.manage != nil, d.to, l)
		if d.offer != nil {
			fields = append(d.offer.fields(l), fields...)
		}
		d.linkPeers(p, fields)
		d.offerConvert(gtx, fields, l)
		d.fields = fields
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return infoTable(gtx, fields, false)
		}))
		if d.manage != nil {
			rows = append(rows, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return d.layoutManage(gtx, l)
			}))
		}
		// Telegram Desktop's terms of Stars, under a gift that is not unique
		// and was bought for Stars, which the account does not manage.
		if d.manage == nil && !g.Unique && g.Stars > 0 {
			rows = append(rows, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				text := l.Format("gift.terms", map[string]string{"link": l.T("gift.terms_link")})
				return clickTarget(gtx, &d.terms, gtx.Dp(4), func(gtx layout.Context) layout.Dimensions {
					pointer.CursorPointer.Add(gtx.Ops)
					return centeredLabel(gtx, text, token.TypestyleBodySmall, scheme(gtx).Primary.Color, 0)
				})
			}))
		}
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if art.Err != nil && art.Err != d.told {
				d.modal.Toast(mediaErrorText(art.Err))
			}
			d.told = art.Err
			if art.Err != nil {
				return layout.Inset{Top: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return textButton(gtx, &d.retry, l.T("history.retry"))
				})
			}
			return layout.Dimensions{}
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

// giftFields are the rows of the table of the gift of m, as Telegram
// Desktop's AddCreditsHistoryEntryTable: a unique gift's owner (a peer,
// else the name or the address Telegram gives) and the account that hosts
// it, or who sent one that is not (a hidden name to its owner, own) and who
// got it (to, when known); the date, the value in Stars of one that is not
// unique, and a unique one's attributes with their rarity.
func giftFields(m model.Message, own bool, to giftPeer, l localization.Catalog) []infoRow {
	g := m.Gift
	var fields []infoRow
	if g.Unique {
		switch {
		case g.OwnerID != 0 && g.OwnerPeer != "":
			fields = append(fields, infoRow{label: l.T("gift.owner"), value: g.OwnerPeer, accent: true, peer: giftPeer{g.OwnerID, g.OwnerPeer}})
		case g.OwnerName != "":
			fields = append(fields, infoRow{label: l.T("gift.owner"), value: g.OwnerName})
		case g.OwnerAddress != "":
			fields = append(fields, infoRow{label: l.T("gift.owner"), value: shortTonAddress(g.OwnerAddress), accent: true})
		}
		if g.HostID != 0 && g.HostName != "" {
			fields = append(fields, infoRow{label: l.T("gift.telegram"), value: g.HostName, accent: true, peer: giftPeer{g.HostID, g.HostName}})
		}
	} else {
		// The sender of a hidden name, told to its owner only.
		row := infoRow{label: l.T("gift.from"), value: g.SenderName, peer: giftPeer{g.SenderID, g.SenderName}}
		if g.SenderName == "" || g.SenderHidden && !own {
			row.value, row.peer = l.T("gift.hidden_sender"), giftPeer{}
		}
		fields = append(fields, row)
		if to.id != 0 {
			fields = append(fields, infoRow{label: l.T("gift.to"), value: to.name, peer: to})
		}
	}
	if !m.Date.IsZero() {
		fields = append(fields, infoRow{label: l.T("gift.date"), value: m.Date.Local().Format("02.01.2006 15:04")})
	}
	if !g.Unique {
		fields = append(fields, infoRow{label: l.T("gift.value"), value: l.Count("gift.stars", int(g.Stars), nil)})
		return fields
	}
	return append(fields,
		infoRow{label: l.T("gift.model"), value: g.Model, badge: giftRarityText(g.ModelRarity, l)},
		infoRow{label: l.T("gift.symbol"), value: g.Symbol, badge: giftRarityText(g.SymbolRarity, l)},
		infoRow{label: l.T("gift.backdrop"), value: g.Backdrop, badge: giftRarityText(g.BackdropRarity, l)},
		infoRow{label: l.T("gift.quantity"), value: l.Count("gift.issued", g.Issued, map[string]string{"amount": strconv.Itoa(g.Total)})},
	)
}

// giftRarityText is a rarity in permille as the percent its badge shows, or
// the name of one that has a name; empty for none.
func giftRarityText(permille int, l localization.Catalog) string {
	switch permille {
	case model.RarityUncommon:
		return l.T("gift.rarity_uncommon")
	case model.RarityRare:
		return l.T("gift.rarity_rare")
	case model.RarityEpic:
		return l.T("gift.rarity_epic")
	case model.RarityLegendary:
		return l.T("gift.rarity_legendary")
	}
	switch {
	case permille <= 0:
		return ""
	case permille%10 == 0:
		return fmt.Sprintf("%d%%", permille/10)
	}
	return fmt.Sprintf("%.1f%%", float64(permille)/10)
}

// shortTonAddress is a TON address with its middle cut, as an owner's in a
// table; a domain (name.t.me, name.ton) stays whole.
func shortTonAddress(address string) string {
	address = strings.TrimSpace(address)
	if len(address) <= 20 || strings.Contains(address, ".") {
		return address
	}
	return address[:8] + "…" + address[len(address)-8:]
}

// Drop old presentation textures independently of the media cache. Otherwise
// gift colorization would keep decoder frames alive after that cache evicts them.
func (p *chatInfo) trimGiftRows() {
	for len(p.giftRows) > 96 {
		var key model.MessageKey
		var oldest *giftRow
		for k, r := range p.giftRows {
			if r.seen+1 < p.giftGeneration && (oldest == nil || r.seen < oldest.seen) {
				key, oldest = k, r
			}
		}
		if oldest == nil {
			return
		}
		delete(p.giftRows, key)
	}
}
