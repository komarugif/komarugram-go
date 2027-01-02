// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"image"
	"io"
	"strconv"
	"strings"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/scroll"

	"gioui.org/io/clipboard"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
)

// collectibleHost is what shows the card of a collectible username: an info,
// or the wallet.
type collectibleHost struct {
	profiles model.PeerProfileSource
	// store sends the name's link to a chat, and linker links the name;
	// each nil where the client cannot.
	store  model.Store
	linker model.UsernameLinker
	// page opens the links to sites.
	page   *chatPage
	avatar avatarLayout
	// private tells whether the account's own address is not to be shown.
	private func() bool
	// openPeer opens the info of the chat the name leads to, in place of
	// the card; changed is called after the name was linked.
	openPeer   func(model.Chat)
	changed    func()
	invalidate func()
}

// collectibleDialog is the public card opened from a profile or the wallet.
// Only Fragment knows which wallet owns the name and which colors to use for
// its cover.
type collectibleDialog struct {
	host                               collectibleHost
	name                               string
	peer, link                         surface
	linking                            usernameLinking
	modal                              modal
	header, close, more, copy, address surface
	menu                               manageMenu
	share                              linkShare
	shareNext                          bool
	validAddress                       bool
	list                               scroll.List
	ready                              bool
	background, next                   *collectibleBackground
	fade                               wdk.FloatTween
	loader                             loadingIndicator
	result                             chan collectibleResult
	cancel                             context.CancelFunc
	info                               *model.CollectibleUsername
	err                                error
}

type collectibleResult struct {
	// The cache answers before Fragment, even when it has no colors.
	cached, found bool
	info          model.CollectibleUsername
	err           error
}

// collectibleHost is the info as what shows the card.
func (p *chatInfo) collectibleHost() collectibleHost {
	store, _ := p.source.(model.Store)
	linker, _ := p.source.(model.UsernameLinker)
	h := collectibleHost{profiles: p.profiles, store: store, linker: linker, page: p.renderer, avatar: p.drawAvatar,
		private: p.hideWalletBalance, changed: p.loadProfile, invalidate: p.invalidate}
	h.openPeer = func(c model.Chat) {
		if p.openLinked != nil && c.ID != p.chat.ID {
			p.openLinked(p, c)
			return
		}
		p.collectible.modal.Close()
	}
	return h
}

func (p *chatInfo) openCollectible(name string) {
	if p.profiles == nil {
		return
	}
	p.closeCollectible()
	p.collectible = newCollectibleDialog(p.collectibleHost(), name)
}

func newCollectibleDialog(h collectibleHost, name string) *collectibleDialog {
	if h.avatar == nil {
		h.avatar = avatar
	}
	d := &collectibleDialog{host: h, name: name, result: make(chan collectibleResult, 2)}
	d.list.Axis = layout.Vertical
	d.modal.Open()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	d.cancel = cancel
	source, invalidate, result := h.profiles, h.invalidate, d.result
	go func() {
		defer cancel()
		defer crash.Recover("collectible username", func(e *crash.Panic) {
			result <- collectibleResult{err: e}
			invalidate()
		})
		backdrop, found := source.CachedCollectibleBackdrop(ctx, name)
		result <- collectibleResult{cached: true, found: found, info: model.CollectibleUsername{Backdrop: backdrop}}
		invalidate()
		info, err := source.CollectibleUsername(ctx, name)
		result <- collectibleResult{info: info, err: err}
		invalidate()
	}()
	return d
}

func (d *collectibleDialog) update(gtx layout.Context, l localization.Catalog) {
	// Both answers may arrive before the first frame. Never draw the
	// default palette in the meantime, even when the cache is slow.
	for len(d.result) > 0 {
		r := <-d.result
		d.ready = true
		if r.cached {
			if r.found {
				d.background = newCollectibleBackground(r.info.Backdrop)
			}
			continue
		}
		d.err = r.err
		if r.err == nil {
			d.info = &r.info
			_, raw := model.WalletAddressForms(d.info.OwnerAddress)
			d.validAddress = raw != ""
			next := newCollectibleBackground(d.info.Backdrop)
			if d.background == nil || d.background.colors != next.colors {
				d.next = next
				d.fade.Duration = token.DurationMedium2
				d.fade.AnimateFor(gtx, wdk.AnimationDialog, 0)
			}
		}
	}
	if d.share.modal.Shown() {
		d.share.modal.Update(gtx, d.share.results != nil)
		return
	}
	if d.linking.modal.Shown() {
		d.linking.update(gtx, d, l)
		return
	}
	if d.host.page.link != "" {
		return
	}
	store := d.host.store
	if !d.menu.update(gtx) {
		d.modal.Update(gtx, false)
	}
	if d.close.Clicked(gtx) {
		d.modal.Close()
	}
	if d.more.Clicked(gtx) {
		items := []manageAction{{iconLink, l.T("info.copy_link"), d.copy.click.Click}}
		if store != nil {
			items = append(items, manageAction{iconForward, l.T("rich.share"), func() { d.shareNext = true }})
		}
		if d.info != nil && d.info.URL != "" {
			items = append(items, manageAction{iconOpenInNew, l.T("info.collectible_fragment"), func() { d.host.page.askLink(d.info.URL) }})
		}
		d.menu.show(items...)
	}
	link := "https://t.me/" + d.name
	if d.shareNext {
		d.shareNext = false
		d.share.begin(gtx, store, link)
	}
	copyText := func(text, key string) {
		gtx.Execute(clipboard.WriteCmd{Type: clipboard.TypeText, Data: io.NopCloser(strings.NewReader(text))})
		d.modal.Toast(l.T(key))
	}
	if d.header.Clicked(gtx) {
		copyText("@"+d.name, "info.username_copied")
	}
	if d.copy.Clicked(gtx) {
		copyText(link, "info.link_copied")
	}
	if d.address.Clicked(gtx) && d.info != nil {
		copyText(d.info.OwnerAddress, "info.copied")
	}
	if d.link.Clicked(gtx) && d.linkable() {
		d.linking.open(d)
	}
	if d.peer.Clicked(gtx) && d.info != nil && d.info.LinkedTo != nil && d.host.openPeer != nil {
		d.host.openPeer(*d.info.LinkedTo)
	}
}

// linkable tells whether the account may link the name.
func (d *collectibleDialog) linkable() bool {
	return d.host.linker != nil && d.info != nil && d.info.Mine && !d.modal.closing
}

func (p *chatInfo) layoutCollectible(gtx layout.Context, l localization.Catalog, animate bool) {
	if p.collectible != nil && !p.collectible.layout(gtx, l, animate) {
		p.closeCollectible()
	}
}

// layout draws the card, and reports whether it is still there.
func (d *collectibleDialog) layout(gtx layout.Context, l localization.Catalog, animate bool) bool {
	if !d.ready {
		return !d.modal.closing
	}
	covered := d.host.page.link != "" || d.menu.open || d.share.modal.Shown() || d.linking.modal.Shown()
	d.modal.confirms(&d.copy.click)
	shown := d.modal.Layout(gtx, covered, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(364))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return d.cover(gtx, l, animate && !covered && d.modal.Entered())
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return d.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
						return layout.Inset{Top: 16, Right: 24, Left: 24, Bottom: 20}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return d.details(gtx, l)
						})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					inset := layout.Inset{Left: 22, Right: 22, Bottom: 22}
					if d.linkable() {
						inset.Bottom = 12
					}
					return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return d.buttons(gtx, l)
					})
				}),
			)
		}, 0)
	})
	if !shown {
		return false
	}
	d.menu.layout(gtx)
	if d.share.modal.Shown() {
		d.share.draw(gtx, l, d.host.avatar, d.modal.Toast, d.host.invalidate)
	}
	d.linking.layout(gtx, d, l)
	return true
}

// buttons copy the name's link, and link a name of the account's.
func (d *collectibleDialog) buttons(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	children := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return filledButton(gtx, &d.copy, l.T("info.collectible_copy"))
	})}
	if d.linkable() {
		children = append(children, vspace(6), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return textButton(gtx, &d.link, l.T("info.name_link"))
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (d *collectibleDialog) details(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if d.err != nil {
		return centeredLabel(gtx, mediaErrorText(d.err), token.TypestyleBodyMedium, scheme(gtx).Error.Color, 0)
	}
	if d.info == nil {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return d.loader.sized(gtx, l, 32)
		})
	}
	info := d.info
	var rows []infoRow
	if to := info.LinkedTo; to != nil {
		rows = append(rows, infoRow{label: l.T("info.name_linked"), value: linkedName(*to, d.host, l),
			peer: giftPeer{to.ID, to.Title}, open: &d.peer, avatar: d.host.avatar})
	} else if info.Mine && !info.LinkedToWallet {
		rows = append(rows, infoRow{label: l.T("info.name_linked"), value: l.T("info.name_not_linked")})
	}
	if info.LinkedToWallet {
		rows = append(rows, infoRow{label: "TON DNS", value: l.T("info.name_wallet")})
	}
	if owner := info.OwnerAddress; owner != "" && !(info.Mine && d.host.private != nil && d.host.private()) {
		row := infoRow{label: l.T("gift.owner"), value: owner}
		if d.validAddress {
			row.cell = func(gtx layout.Context) layout.Dimensions {
				return d.ownerAddress(gtx, owner, l)
			}
		}
		rows = append(rows, row)
	}
	rows = append(rows,
		infoRow{label: l.T("info.collectible_date"), value: dayOfMonth(l, info.Bought.Local(), gtx.Now, true)},
		infoRow{label: l.T("info.collectible_price"), cell: func(gtx layout.Context) layout.Dimensions {
			return collectiblePriceCell(gtx, *info, l)
		}},
	)
	return infoTable(gtx, rows, true)
}

// Four groups fit across the desktop card. Allow roughly three em per
// group including the space, and wrap sooner on a phone or at larger type.
func (d *collectibleDialog) ownerAddress(gtx layout.Context, owner string, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	col := sc.Surface.OnColor
	muted := token.LerpColor(sc.SurfaceVariant.OnColor, sc.Primary.Color, .45)
	perLine := max(1, min(4, gtx.Constraints.Max.X/max(1, gtx.Sp(39))))
	block := groupedWalletAddress(gtx, owner, col, muted, 13.0/12, perLine)
	macro := op.Record(gtx.Ops)
	dims := block.Layout(gtx)
	call := macro.Stop()
	style := surfaceStyle{radius: gtx.Dp(4), content: col, button: l.T("wallet.receive_copy_address")}
	return d.address.Layout(gtx, dims.Size, style, func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return dims
	})
}

// The blue gem replaces the unit on screen. Keep it in the spoken price.
func collectiblePriceCell(gtx layout.Context, info model.CollectibleUsername, l localization.Catalog) layout.Dimensions {
	crypto, fiat := collectibleAmounts(info, l)
	price := richLabel{style: token.TypestyleBodySmall, color: scheme(gtx).Surface.OnColor,
		runs: []model.TextRun{{Text: crypto, Bold: true}, {Text: fiat}}}
	if info.CryptoCurrency != "TON" {
		return price.Layout(gtx)
	}
	dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			px := gtx.Sp(18)
			return walletGem(withSize(gtx, image.Pt(px, px)), token.NewMatColorFromHexRGB(0x0098ea))
		}),
		layout.Flexed(1, price.layout),
	)
	defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
	semantic.LabelOp(crypto + " TON" + fiat).Add(gtx.Ops)
	return dims
}

// collectibleAmounts returns the bold amount and its optional fiat equivalent.
func collectibleAmounts(info model.CollectibleUsername, l localization.Catalog) (crypto, fiat string) {
	decimal := l.T("number.decimal")
	crypto = info.CryptoCurrency + " " + strconv.FormatInt(info.CryptoAmount, 10)
	if info.CryptoCurrency == "TON" {
		crypto = decimalAmount(info.CryptoAmount, 9, decimal)
	}
	if info.Currency == "" {
		return crypto, ""
	}
	fiat = decimalAmount(info.Amount, 2, decimal)
	if info.Currency == "USD" {
		fiat = "$" + fiat
	} else {
		fiat += " " + info.Currency
	}
	return crypto, " (" + fiat + ")"
}

// decimalAmount is amount of units with exp digits after the point, with
// at least two of them and no zeros at the end beyond.
func decimalAmount(amount int64, exp int, point string) string {
	sign := ""
	if amount < 0 {
		sign, amount = "-", -amount
	}
	unit := int64(1)
	for range exp {
		unit *= 10
	}
	minor := strings.TrimRight(fmt.Sprintf("%0*d", exp, amount%unit), "0")
	for len(minor) < min(2, exp) {
		minor += "0"
	}
	if minor == "" {
		return sign + strconv.FormatInt(amount/unit, 10)
	}
	return sign + strconv.FormatInt(amount/unit, 10) + point + minor
}
