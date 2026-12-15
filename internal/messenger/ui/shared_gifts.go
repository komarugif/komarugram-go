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
	seen                       uint64
	click                      widget.Clickable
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
	// told is the failure to load the gift told in the toast last.
	told error
	// manage shows, hides and pins the gift, of a profile the account
	// manages; nil elsewhere, as for a gift of the history. toggleShow
	// and togglePin are its links, done what they started, busy while
	// they go on.
	manage                *giftManage
	toggleShow, togglePin surface
	done                  chan giftDone
	// pinnedText is the toast of a gift pinned, in the dialog's language.
	pinnedText string
}

// giftManage is what a gift's dialog needs to show, hide and pin it.
type giftManage struct {
	store model.GiftManager
	chat  int64
	// channel tells a channel's gifts, whose texts are the channel's.
	channel bool
	// changed tells the profile what became of the gift: shown or hidden,
	// and when pinned changed, the gifts pinned after, in their order.
	changed func(g model.Gift, pinned []model.Gift, pinChanged bool)
}

// giftDone is what a call of giftManage did.
type giftDone struct {
	gift       model.Gift
	pinned     []model.Gift
	pinChanged bool
	err        error
}

// newGiftDialog opens the dialog of the gift of m.
func newGiftDialog(m model.Message) *giftDialog {
	d := &giftDialog{message: m, list: scroll.List{List: layout.List{Axis: layout.Vertical}}}
	d.modal.Open()
	return d
}

// openGift opens the dialog of the gift of m, which shows, hides and pins
// it where the account manages the profile's gifts, as Telegram Desktop's
// canManageGifts: its own, a channel's it owns.
func (p *chatInfo) openGift(m model.Message) {
	p.gift = newGiftDialog(m)
	store, ok := p.collection.(model.GiftManager)
	if !ok || m.Gift == nil || !m.Gift.CanManage() || p.own == nil && !p.profile.ManageUsernames {
		return
	}
	p.gift.manage = &giftManage{store: store, chat: p.chat.ID, channel: p.chat.Kind == model.KindChannel, changed: p.giftChanged}
}

// giftChanged puts what became of g in the gifts shown: the gift itself,
// and where its pin changed, which are pinned, those first in their order,
// as Telegram lists them, and the cover, asked for again.
func (p *chatInfo) giftChanged(g model.Gift, pinned []model.Gift, pinChanged bool) {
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
		}
		p.messages[i].Gift = &next
	}
	if pinChanged {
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
	}
	p.loadProfile()
	p.invalidate()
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
	return target.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		pointer.CursorPointer.Add(gtx.Ops)
		return draw(gtx)
	})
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
	return p.layoutGiftTarget(gtx, &r.click, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Max
		bounds := image.Rectangle{Max: size}
		defer clip.UniformRRect(bounds, gtx.Dp(12)).Push(gtx.Ops).Pop()
		fg := scheme(gtx).Surface.OnColor
		if g.HasBackdrop {
			if r.background == nil {
				r.background = giftGradient(g)
			}
			widget.Image{Src: p.renderer.images.Op(r.background), Fit: widget.Fill}.Layout(gtx)
			fg = token.NewMatColorFromHexRGB(g.TextColor)
		} else {
			fillRounded(gtx, scheme(gtx).Surface.Color, size, gtx.Dp(12))
		}
		if g.Pattern != nil && g.HasBackdrop {
			pattern := model.Message{Key: m.Key, Kind: model.MessageSticker, Media: g.Pattern}
			st := p.renderer.media.StatusFit(pattern, false, image.Pt(64, 64), false)
			if st.Frame != nil {
				if r.patternSource != st.Frame {
					r.patternSource = st.Frame
					r.patternTint = tintGiftPattern(st.Frame, g.PatternColor)
				}
				for _, at := range [][2]float32{{.05, .08}, {.62, .02}, {.76, .38}, {.06, .56}, {.60, .74}} {
					box := gtx
					box.Constraints = layout.Exact(image.Pt(gtx.Dp(34), gtx.Dp(34)))
					offset(box, image.Pt(int(at[0]*float32(size.X)), int(at[1]*float32(size.Y))), func(gtx layout.Context) layout.Dimensions {
						return widget.Image{Src: p.renderer.images.Op(r.patternTint), Fit: widget.Contain}.Layout(gtx)
					})
				}
			}
		}

		semantic.LabelOp(g.Title).Add(gtx.Ops)
		art := max(1, min(size.X, size.Y)*65/100)
		box := gtx
		box.Constraints = layout.Exact(image.Pt(art, art))
		offset(box, image.Pt((size.X-art)/2, (size.Y-art)/2+gtx.Dp(4)), func(gtx layout.Context) layout.Dimensions {
			p.renderer.drawGiftArt(gtx, m, r, animate, r.click.Hovered())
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
		giftMarks(gtx, g, size)
		return layout.Dimensions{Size: size}
	})
}

// giftMarks draws over a gift's card the marks Telegram Desktop draws: a
// crossed eye in the middle of one hidden from the profile, which its
// owner still sees, and the pin of one pinned to the top, in the corner a
// unique gift's ribbon leaves.
func giftMarks(gtx layout.Context, g *model.Gift, size image.Point) {
	white := token.NewMatColorFromHexRGB(0xffffff)
	mark := func(at image.Point, side, icon int, plate token.MatColor, draw wdk.IconWidget) {
		box := gtx
		box.Constraints = layout.Exact(image.Pt(side, side))
		offset(box, at, func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, plate, image.Pt(side, side), side/2)
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(image.Pt(icon, icon))
				return draw(gtx, white)
			})
		})
	}
	if g.Unsaved {
		side := min(gtx.Dp(34), min(size.X, size.Y)/3)
		mark(image.Pt((size.X-side)/2, (size.Y-side)/2), side, side*58/100, token.NewMatColorFromHexRGBA(0x99000000), iconVisibilityOff)
		return
	}
	if g.PinnedToTop {
		side := gtx.Dp(24)
		at := image.Pt(size.X-side-gtx.Dp(6), gtx.Dp(6))
		if g.Unique {
			at = image.Pt(gtx.Dp(8), gtx.Dp(8))
		}
		mark(at, side, gtx.Dp(14), token.NewMatColorFromHexRGBA(0x88000000), iconPinChat)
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
		dims := p.list.Layout(gtx, rows+1, func(gtx layout.Context, i int) layout.Dimensions {
			if i == rows {
				return p.inColumn(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 12, Bottom: 12, Left: 28, Right: 28}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return p.status(gtx, l) })
				})
			}
			for j := 0; j < cols && i*cols+j < len(p.messages); j++ {
				box := gtx
				box.Constraints = layout.Exact(image.Pt(w, h))
				offset(box, image.Pt(side+j*(w+gap), gap), func(gtx layout.Context) layout.Dimensions { return p.giftCard(gtx, p.messages[i*cols+j], l, animate) })
			}
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, h+gap)}
		})
		if p.more && !p.loading && p.problem == nil && p.list.Position.First+p.list.Position.Count >= rows-2 {
			p.load(false)
		}
		return dims
	})
}
func (p *chatInfo) updateGiftDialog(gtx layout.Context) {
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
	d.modal.Update(gtx, page.link != "")
	if d.modal.closing {
		d.modal.advanceVisibility(gtx)
		return !d.modal.Shown()
	}
	return false
}

const giftDialogRadius = unit.Dp(20)

func giftDialogSize(gtx layout.Context, viewport image.Point) image.Point {
	return image.Pt(min(viewport.X, gtx.Dp(500)), min(viewport.Y, gtx.Dp(710)))
}

// layoutGiftUnderlay draws only the parts of the info that an opaque gift
// dialog leaves visible. The full view is laid out once so its list keeps
// the same viewport. Rectangular clips avoid a stencil mask on the grid.
func (p *chatInfo) layoutGiftUnderlay(gtx layout.Context, viewport image.Point, l localization.Catalog, animate bool) layout.Dimensions {
	if p.gift == nil || !p.gift.modal.Entered() || scheme(gtx).Surface.Color.A != 255 {
		return p.layoutBody(gtx, l, animate)
	}
	size := gtx.Constraints.Max
	giftSize := giftDialogSize(gtx, viewport)
	at := viewport.Sub(giftSize).Div(2).Sub(viewport.Sub(size).Div(2))
	// Keep the rounded corners and an extra pixel for edge antialiasing.
	bounds := image.Rectangle{Max: size}
	covered := image.Rectangle{Min: at, Max: at.Add(giftSize)}.Inset(gtx.Dp(giftDialogRadius) + 1).Intersect(bounds)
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
	covered := page.link != ""
	shown := d.modal.Layout(gtx, covered, func(gtx layout.Context) layout.Dimensions {
		size := giftDialogSize(gtx, gtx.Constraints.Max)
		gtx.Constraints = layout.Exact(size)
		defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(giftDialogRadius)).Push(gtx.Ops).Pop()
		fillRect(gtx, scheme(gtx).Surface.Color, size)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 16, Right: 8, Top: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return label(gtx, l.T("gift.title"), token.TypestyleTitleLarge, scheme(gtx).Surface.OnColor, 1)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return navigationButton(gtx, &d.close, iconClear, l.T("viewer.close"))
						}),
					)
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return d.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions { return d.details(gtx, page, l, animate) })
			}),
		)
	})
	return shown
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
					return d.blockchain.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						pointer.CursorPointer.Add(gtx.Ops)
						text := l.Format("gift.blockchain", map[string]string{"link": l.T("gift.blockchain_link")})
						return centeredLabel(gtx, text, token.TypestyleBodySmall, scheme(gtx).Primary.Color, 2)
					})
				})
			}))
		}
		fields := giftFields(m, d.manage != nil, l)
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return infoTable(gtx, fields)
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
				return d.terms.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					pointer.CursorPointer.Add(gtx.Ops)
					return centeredLabel(gtx, text, token.TypestyleBodySmall, scheme(gtx).Primary.Color, 0)
				})
			}))
		}
		rows = append(rows, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if art.Err != nil && art.Err != d.told {
				d.modal.Toast(mediaErrorText(art.Err))
			}
			d.told = art.Err
			if art.Err != nil {
				return textButton(gtx, &d.retry, l.T("history.retry"))
			}
			return layout.Dimensions{}
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

// giftFields are the rows of the table of the gift of m, as Telegram
// Desktop's AddCreditsHistoryEntryTable: a unique gift's owner (a peer,
// else the name or the address Telegram gives) and the account that hosts
// it, or who sent one that is not (a hidden name to its owner, own); the date, the value in Stars of one that
// is not unique, and a unique one's attributes with their rarity.
func giftFields(m model.Message, own bool, l localization.Catalog) []infoRow {
	g := m.Gift
	var fields []infoRow
	if g.Unique {
		switch {
		case g.OwnerID != 0 && g.OwnerPeer != "":
			fields = append(fields, infoRow{label: l.T("gift.owner"), value: g.OwnerPeer, accent: true})
		case g.OwnerName != "":
			fields = append(fields, infoRow{label: l.T("gift.owner"), value: g.OwnerName})
		case g.OwnerAddress != "":
			fields = append(fields, infoRow{label: l.T("gift.owner"), value: shortTonAddress(g.OwnerAddress), accent: true})
		}
		if g.HostID != 0 && g.HostName != "" {
			fields = append(fields, infoRow{label: l.T("gift.telegram"), value: g.HostName, accent: true})
		}
	} else {
		// The sender of a hidden name, told to its owner only.
		from := g.SenderName
		if from == "" || g.SenderHidden && !own {
			from = l.T("gift.hidden_sender")
		}
		fields = append(fields, infoRow{label: l.T("gift.from"), value: from})
	}
	fields = append(fields, infoRow{label: l.T("gift.date"), value: m.Date.Local().Format("02.01.2006 15:04")})
	if !g.Unique {
		fields = append(fields, infoRow{label: l.T("gift.value"), value: l.Count("gift.stars", int(g.Stars), nil)})
		return fields
	}
	return append(fields,
		infoRow{label: l.T("gift.model"), value: g.Model, badge: giftRarityText(g.ModelRarity)},
		infoRow{label: l.T("gift.symbol"), value: g.Symbol, badge: giftRarityText(g.SymbolRarity)},
		infoRow{label: l.T("gift.backdrop"), value: g.Backdrop, badge: giftRarityText(g.BackdropRarity)},
		infoRow{label: l.T("gift.quantity"), value: l.Count("gift.issued", g.Issued, map[string]string{"amount": strconv.Itoa(g.Total)})},
	)
}

// giftRarityText is a rarity in permille as the percent its badge shows,
// empty for none.
func giftRarityText(permille int) string {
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
