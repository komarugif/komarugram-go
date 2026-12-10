// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"

	"komarugram/internal/crash"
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
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

type giftRow struct {
	seen                       uint64
	click                      widget.Clickable
	background                 image.Image
	patternSource, patternTint image.Image
}
type giftActionResult struct {
	unsave  *bool
	pinned  *bool
	err     error
}

type giftDialog struct {
	message    model.Message
	list       scroll.List
	close      surface
	retry      surface
	terms      widget.Clickable
	blockchain widget.Clickable
	toggleSave surface
	togglePin  surface
	busy       bool
	actionDone chan giftActionResult
	artHover   gesture.Hover
	modal      modal
	// told is the failure to load the gift told in the toast last.
	told error
}

func (p *chatInfo) canManageGifts() bool {
	return p.own != nil || p.profile.ManageUsernames
}

func (p *chatInfo) giftManager() model.GiftManager {
	if m, ok := p.collection.(model.GiftManager); ok {
		return m
	}
	if m, ok := p.source.(model.GiftManager); ok {
		return m
	}
	return nil
}

func formatTonAddressShort(addr string) string {
	addr = strings.TrimSpace(addr)
	if len(addr) <= 20 || strings.Contains(addr, ".") {
		return addr
	}
	return addr[:8] + "…" + addr[len(addr)-8:]
}

// newGiftDialog opens the dialog of the gift of m.
func newGiftDialog(m model.Message) *giftDialog {
	d := &giftDialog{message: m, list: scroll.List{List: layout.List{Axis: layout.Vertical}}}
	d.modal.Open()
	return d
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
func (p *chatInfo) drawGiftArt(gtx layout.Context, m model.Message, target any, animate, hovered bool) chatmedia.Status {
	size := gtx.Constraints.Max
	if m.Media == nil {
		return chatmedia.Status{}
	}
	// As Telegram Desktop plays gifts: up to 60 pictures a second.
	hover := mediaHover(gtx, target, animate && wdk.AnimationAllowed(gtx, wdk.AnimationGift), hovered)
	hover.FullRate, hover.VideoLoop = true, true
	st := p.renderer.media.StatusHover(m, size, false, hover)
	im := st.Frame
	if im == nil {
		im = st.Preview
	}
	if im != nil {
		widget.Image{Src: p.renderer.images.Op(im), Fit: widget.Contain}.Layout(gtx)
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
		p.gift = newGiftDialog(m)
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
			p.drawGiftArt(gtx, m, r, animate, r.click.Hovered())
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

		// The sender avatar sits above the art and background, inside the top left corner.
		avatarSize := unit.Dp(32)
		av := gtx
		av.Constraints = layout.Exact(image.Pt(gtx.Dp(avatarSize+4), gtx.Dp(avatarSize+4)))
		offset(av, image.Pt(gtx.Dp(4), gtx.Dp(4)), func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, scheme(gtx).Surface.Color, gtx.Constraints.Max, gtx.Dp(avatarSize/2+2))
			return layout.UniformInset(2).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if g.SenderID != 0 && (!g.SenderHidden || p.canManageGifts()) && p.drawAvatar != nil {
					return p.drawAvatar(gtx, g.SenderID, model.KindUser, g.SenderName, avatarSize)
				}
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(32), gtx.Dp(32)))
					return iconPersonal(gtx, scheme(gtx).SurfaceVariant.OnColor)
				})
			})
		})
		if g.PinnedToTop && !g.Unsaved {
			pinBadge := gtx.Dp(24)
			pinIcon := gtx.Dp(14)
			pb := gtx
			pb.Constraints = layout.Exact(image.Pt(pinBadge, pinBadge))
			// Place at top-right (or top-left next to avatar for unique gifts with ribbon).
			pinAt := image.Pt(size.X-pinBadge-gtx.Dp(6), gtx.Dp(6))
			if g.Unique {
				pinAt = image.Pt(gtx.Dp(42), gtx.Dp(8))
			}
			offset(pb, pinAt, func(gtx layout.Context) layout.Dimensions {
				fillRounded(gtx, token.NewMatColorFromHexRGBA(0x88000000), image.Pt(pinBadge, pinBadge), pinBadge/2)
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Exact(image.Pt(pinIcon, pinIcon))
					return iconPinChat(gtx, token.NewMatColorFromHexRGB(0xffffff))
				})
			})
		}
		if g.Unsaved {
			badge := min(gtx.Dp(34), min(size.X, size.Y)/3)
			iconSide := badge * 58 / 100
			bg := gtx
			bg.Constraints = layout.Exact(image.Pt(badge, badge))
			offset(bg, image.Pt((size.X-badge)/2, (size.Y-badge)/2), func(gtx layout.Context) layout.Dimensions {
				fillRounded(gtx, token.NewMatColorFromHexRGBA(0x99000000), image.Pt(badge, badge), badge/2)
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Exact(image.Pt(iconSide, iconSide))
					return iconVisibilityOff(gtx, token.NewMatColorFromHexRGB(0xffffff))
				})
			})
		}
		return layout.Dimensions{Size: size}
	})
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
	d := p.gift
	if d == nil {
		return
	}
	if d.actionDone != nil {
		select {
		case res := <-d.actionDone:
			d.busy = false
			d.actionDone = nil
			if res.err != nil {
				d.modal.Toast(res.err.Error())
			} else if d.message.Gift != nil {
				g := d.message.Gift
				if res.unsave != nil {
					g.Unsaved = *res.unsave
					if g.Unsaved {
						g.PinnedToTop = false
					}
				}
				if res.pinned != nil {
					g.PinnedToTop = *res.pinned
				}
				for i := range p.messages {
					if p.messages[i].Key == d.message.Key && p.messages[i].Gift != nil {
						p.messages[i].Gift.Unsaved = g.Unsaved
						p.messages[i].Gift.PinnedToTop = g.PinnedToTop
						break
					}
				}
			}
		default:
		}
	}
	if d.close.Clicked(gtx) {
		d.modal.Close()
	}
	if d.terms.Clicked(gtx) {
		p.renderer.askLink("https://telegram.org/tos/stars/ua")
	}
	if d.blockchain.Clicked(gtx) && d.message.Gift != nil {
		addr := d.message.Gift.GiftAddress
		if addr == "" {
			addr = d.message.Gift.OwnerAddress
		}
		if addr != "" {
			p.renderer.askLink("https://tonviewer.com/" + addr)
		}
	}
	if d.retry.Clicked(gtx) {
		p.renderer.media.Retry(d.message)
	}
	if !d.busy && d.message.Gift != nil && p.canManageGifts() && d.message.Gift.CanManage() {
		if mgr := p.giftManager(); mgr != nil {
			if d.toggleSave.Clicked(gtx) {
				nextUnsave := !d.message.Gift.Unsaved
				giftCopy := *d.message.Gift
				chatID := p.chat.ID
				ch := make(chan giftActionResult, 1)
				d.busy, d.actionDone = true, ch
				go func() {
					defer crash.Recover("save gift", func(panicErr *crash.Panic) { ch <- giftActionResult{err: panicErr} })
					err := mgr.SaveGift(context.Background(), chatID, giftCopy, nextUnsave)
					u := nextUnsave
					ch <- giftActionResult{unsave: &u, err: err}
					if p.invalidate != nil {
						p.invalidate()
					}
				}()
			}
			if d.togglePin.Clicked(gtx) && !d.message.Gift.Unsaved {
				nextPin := !d.message.Gift.PinnedToTop
				chatID := p.chat.ID
				var pinned []model.Gift
				for _, msg := range p.messages {
					if msg.Gift == nil {
						continue
					}
					if msg.Key == d.message.Key {
						if nextPin {
							pinned = append(pinned, *msg.Gift)
						}
					} else if msg.Gift.PinnedToTop {
						pinned = append(pinned, *msg.Gift)
					}
				}
				ch := make(chan giftActionResult, 1)
				d.busy, d.actionDone = true, ch
				go func() {
					defer crash.Recover("pin gift", func(panicErr *crash.Panic) { ch <- giftActionResult{err: panicErr} })
					err := mgr.ToggleGiftPin(context.Background(), chatID, pinned)
					pin := nextPin
					ch <- giftActionResult{pinned: &pin, err: err}
					if p.invalidate != nil {
						p.invalidate()
					}
				}()
			}
		}
	}
	d.modal.Update(gtx, p.renderer.link != "")
	if d.modal.closing {
		// Retire the dialog before laying out the gifts, so their pointer
		// handlers are ready on the frame the scrim disappears.
		d.modal.advanceVisibility(gtx)
		if !d.modal.Shown() {
			p.gift = nil
		}
	}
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
	d := p.gift
	if d == nil {
		return
	}
	covered := p.renderer.link != ""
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
				return d.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions { return p.giftDetails(gtx, d, l, animate) })
			}),
		)
	})
	if !shown && p.gift == d {
		p.gift = nil
	}
}

func (p *chatInfo) giftDetails(gtx layout.Context, d *giftDialog, l localization.Catalog, animate bool) layout.Dimensions {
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
			}), vspace(12)}
		if g.OnBlockchain() {
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return d.blockchain.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						pointer.CursorPointer.Add(gtx.Ops)
						return centeredLabel(gtx, l.T("gift.blockchain"), token.TypestyleBodySmall, scheme(gtx).Primary.Color, 2)
					})
				})
			}))
		}
		type giftTableRow struct {
			label  string
			value  string
			badge  string
			accent bool
		}
		formatRarity := func(permille int) string {
			if permille <= 0 {
				return ""
			}
			if permille%10 == 0 {
				return fmt.Sprintf("%d%%", permille/10)
			}
			return fmt.Sprintf("%.1f%%", float64(permille)/10)
		}
		own := p.canManageGifts()
		var fields []giftTableRow
		if g.OnBlockchain() {
			owner := formatTonAddressShort(g.OwnerAddress)
			if owner == "" {
				owner = g.OwnerName
			}
			if owner != "" {
				fields = append(fields, giftTableRow{label: l.T("gift.owner"), value: owner, accent: true})
			}
			if g.OwnerName != "" && g.OwnerName != owner {
				fields = append(fields, giftTableRow{label: l.T("gift.telegram"), value: g.OwnerName})
			}
		} else {
			from := g.SenderName
			if from == "" || (g.SenderHidden && !own) {
				from = l.T("gift.hidden_sender")
			}
			fields = append(fields, giftTableRow{label: l.T("gift.from"), value: from})
		}
		fields = append(fields, giftTableRow{label: l.T("gift.date"), value: m.Date.Local().Format("02.01.2006 15:04")})
		if !g.Unique {
			fields = append(fields, giftTableRow{label: l.T("gift.value"), value: l.Count("gift.stars", int(g.Stars), nil)})
		}
		if g.Message != "" {
			fields = append(fields, giftTableRow{label: l.T("gift.message"), value: g.Message})
		}
		if g.Unique {
			fields = append(fields,
				giftTableRow{label: l.T("gift.model"), value: g.Model, badge: formatRarity(g.ModelRarity)},
				giftTableRow{label: l.T("gift.symbol"), value: g.Symbol, badge: formatRarity(g.SymbolRarity)},
				giftTableRow{label: l.T("gift.backdrop"), value: g.Backdrop, badge: formatRarity(g.BackdropRarity)},
				giftTableRow{label: l.T("gift.quantity"), value: l.Count("gift.issued", g.Issued, map[string]string{"amount": strconv.Itoa(g.Total)})},
			)
		}
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			radius := gtx.Dp(10)
			borderCol := sc.OutlineVariant.SetOpacity(0.55)
			leftBg := sc.SurfaceContainerHigh.SetOpacity(0.45)
			labelW := gtx.Constraints.Max.X * 34 / 100
			borderW := max(1, gtx.Dp(1))

			macro := op.Record(gtx.Ops)
			var tableRows []layout.FlexChild
			for idx, field := range fields {
				if idx > 0 {
					tableRows = append(tableRows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						fillRect(gtx, borderCol, image.Pt(gtx.Constraints.Max.X, borderW))
						return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, borderW)}
					}))
				}
				f := field
				tableRows = append(tableRows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 10, Bottom: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lgtx := gtx
								lgtx.Constraints.Min.X = labelW
								lgtx.Constraints.Max.X = labelW
								return layout.Inset{Left: 14, Right: 10}.Layout(lgtx, func(gtx layout.Context) layout.Dimensions {
									return label(gtx, f.label, token.TypestyleLabelLarge, sc.Surface.OnColor, 2)
								})
							}),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Left: 14, Right: 14}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									valCol := sc.Surface.OnColor
									if f.accent {
										valCol = sc.Primary.Color
									}
									if f.badge == "" {
										return label(gtx, f.value, token.TypestyleBodyMedium, valCol, 3)
									}
									return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return label(gtx, f.value, token.TypestyleBodyMedium, valCol, 2)
										}),
										layout.Rigid(layout.Spacer{Width: 8}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											bm := op.Record(gtx.Ops)
											bd := layout.Inset{Left: 7, Right: 7, Top: 2, Bottom: 2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return label(gtx, f.badge, token.TypestyleLabelSmall, sc.Primary.Color, 1)
											})
											bc := bm.Stop()
											fillRounded(gtx, sc.Primary.Color.SetOpacity(0.16), bd.Size, bd.Size.Y/2)
											bc.Add(gtx.Ops)
											return bd
										}),
									)
								})
							}),
						)
					})
				}))
			}
			dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx, tableRows...)
			content := macro.Stop()

			// Draw clipped left-column tint, content, vertical divider, and outer border.
			stack := clip.UniformRRect(image.Rectangle{Max: dims.Size}, radius).Push(gtx.Ops)
			fillRect(gtx, leftBg, image.Pt(labelW, dims.Size.Y))
			content.Add(gtx.Ops)
			offset(gtx, image.Pt(labelW, 0), func(gtx layout.Context) layout.Dimensions {
				fillRect(gtx, borderCol, image.Pt(borderW, dims.Size.Y))
				return layout.Dimensions{}
			})
			stack.Pop()

			paint.FillShape(gtx.Ops, borderCol.AsNRGBA(), clip.Stroke{
				Path:  clip.UniformRRect(image.Rectangle{Max: dims.Size}, radius).Path(gtx.Ops),
				Width: float32(borderW),
			}.Op())
			return dims
		}))
		if own && !g.OnBlockchain() && g.SenderHidden && g.SenderName != "" {
			rows = append(rows, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, l.T("gift.sender_only_you"), token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 2)
			}))
		}
		if own && g.CanManage() && p.giftManager() != nil {
			note := l.T("gift.visible_note")
			saveLabel := l.T("gift.hide")
			if g.Unsaved {
				note = l.T("gift.hidden_note")
				saveLabel = l.T("gift.show")
			}
			rows = append(rows, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, note, token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 2)
			}), vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				btns := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if d.busy {
							gtx = gtx.Disabled()
						}
						return textButton(gtx, &d.toggleSave, saveLabel)
					}),
				}
				if !g.Unsaved {
					pinLabel := l.T("gift.pin")
					if g.PinnedToTop {
						pinLabel = l.T("gift.unpin")
					}
					btns = append(btns, layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if d.busy {
							gtx = gtx.Disabled()
						}
						return textButton(gtx, &d.togglePin, pinLabel)
					}))
				}
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, btns...)
				})
			}))
		}
		rows = append(rows, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			text := l.Format("gift.terms", map[string]string{"link": l.T("gift.terms_link")})
			return d.terms.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				pointer.CursorPointer.Add(gtx.Ops)
				return centeredLabel(gtx, text, token.TypestyleBodySmall, scheme(gtx).Primary.Color, 0)
			})
		}), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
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
