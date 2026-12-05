// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"image"
	"io"
	"strings"

	"gio-mw/token"
	"gio-mw/widget/scroll"
	"rsc.io/qr"

	"gioui.org/io/clipboard"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type walletReceiveDialog struct {
	modal               modal
	address             string
	code                *qr.Code
	body                scroll.List
	copyAddress, copyQR surface
	close               surface
}

func walletCanReceive(account model.WalletAccount, private bool) bool {
	ready := account.Account == model.WalletReady || account.Account == model.WalletFailed
	return ready && !private && !account.Unavailable && !account.Provisioning && account.Address != ""
}

func (d *walletReceiveDialog) open(address string) {
	code, err := qr.Encode(address, qr.Q)
	if err != nil {
		return
	}
	d.address, d.code = address, code
	d.body.Axis = layout.Vertical
	d.modal.Open()
}

func (d *walletReceiveDialog) dismiss() bool {
	if !d.modal.Shown() {
		return false
	}
	*d = walletReceiveDialog{}
	return true
}

func (d *walletReceiveDialog) update(gtx layout.Context, l localization.Catalog) {
	d.modal.Update(gtx, false)
	if d.modal.closing || d.close.Clicked(gtx) {
		d.modal.Close()
		return
	}
	if d.copyAddress.Clicked(gtx) {
		gtx.Execute(clipboard.WriteCmd{Type: clipboard.TypeText, Data: io.NopCloser(strings.NewReader(d.address))})
		d.modal.Toast(l.T("info.copied"))
	}
	if d.copyQR.Clicked(gtx) {
		gtx.Execute(clipboard.WriteCmd{Type: "image/png", Data: io.NopCloser(bytes.NewReader(d.code.PNG()))})
		d.modal.Toast(l.T("info.qr_copied"))
	}
}

func (d *walletReceiveDialog) layout(gtx layout.Context, l localization.Catalog) {
	if !d.modal.Shown() {
		return
	}
	shown := d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(376))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return label(gtx, l.T("wallet.add_funds"), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return navigationButton(gtx, &d.close, iconClear, l.T("viewer.close"))
						}),
					)
				}),
				vspace(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return d.body.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions { return d.layoutQR(gtx, l) }),
							vspace(12),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min.X = gtx.Constraints.Max.X
								return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return layoutWalletAddress(gtx, d.address, false, sc.Surface.OnColor)
								})
							}),
							vspace(12),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return centeredLabel(gtx, l.T("wallet.receive_about"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
							}),
						)
					})
				}),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return filledButton(gtx, &d.copyAddress, l.T("wallet.receive_copy_address"))
				}),
			)
		}, defaultCardPadding)
	})
	if !shown {
		*d = walletReceiveDialog{}
	}
}

func (d *walletReceiveDialog) layoutQR(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	// A four-module quiet zone keeps the code scannable in either theme.
	const quiet = 4
	module := min(gtx.Constraints.Max.X, gtx.Dp(200)) / (d.code.Size + 2*quiet)
	if module == 0 {
		return layout.Dimensions{}
	}
	side := (d.code.Size + 2*quiet) * module
	size := image.Pt(side, side)
	ink := token.NewMatColorFromHexRGB(0)
	style := surfaceStyle{background: white, content: ink, button: l.T("wallet.receive_copy_qr")}
	return d.copyQR.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		drawQR(gtx, d.code, image.Pt(quiet*module, quiet*module), module, image.Rectangle{}, ink)
		return layout.Dimensions{Size: size}
	})
}
