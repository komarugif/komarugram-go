// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"gio-mw/defaults"
	"gio-mw/exp/appearance"
	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type testnetWalletWindow struct {
	window *appwindow.Window
	page   *walletPage
	l      localization.Catalog
	theme  *token.Theme
	dark   bool
}

// TestnetWalletSpec opens Money on an explicitly selected testnet source.
func TestnetWalletSpec(source model.WalletSection, l localization.Catalog, watch func(func()), close func()) appwindow.Spec {
	return appwindow.Spec{
		Options: appwindow.Options{Title: l.T("wallet.testnet_title"), Width: 620, Height: 760},
		Build: func(w *appwindow.Window) appwindow.Content {
			page := newWalletPage(source, nil, nil, nil, nil)
			page.explorer.testnet = true
			// The page invalidates the window when its jobs end, as the
			// main window's page does; today it matters for nothing the
			// testnet source shows, tomorrow it may.
			page.invalidate = w.Invalidate
			watch(w.Invalidate)
			source.WalletRefresh()
			return &testnetWalletWindow{window: w, page: page, l: l}
		},
		Closed: close,
	}
}

func (w *testnetWalletWindow) Theme(gtx layout.Context) *token.Theme {
	dark := w.window.Appearance != nil && w.window.Appearance.Scheme() == appearance.Dark
	if w.theme == nil || dark != w.dark {
		w.theme, w.dark = defaults.NewTheme(gtx, appColors{}.scheme(dark)), dark
		w.window.SetFrameDark(dark)
		w.window.SetFrameColor(w.theme.Scheme.Surface.Color.AsNRGBA())
	}
	return w.theme
}

func (w *testnetWalletWindow) Update(gtx layout.Context) { w.page.Update(gtx, w.l, false) }

func (w *testnetWalletWindow) Layout(gtx layout.Context) {
	paint.Fill(gtx.Ops, scheme(gtx).Surface.Color.AsNRGBA())
	w.page.Layout(gtx, w.l, false)
}

func (w *testnetWalletWindow) RecoverFrame() bool { return w.page.dismissOverlays() }

func (p *walletPage) updateTestnetTransfer(gtx layout.Context, sender model.WalletTestnetSender) {
	state := sender.WalletTransfer()
	check := p.checkTransfer.Clicked(gtx)
	if state.NeedsCheck() && !state.Busy {
		if check || !gtx.Now.Before(state.CheckAfter) {
			sender.WalletCheckTransfer()
		} else {
			gtx.Execute(op.InvalidateCmd{At: state.CheckAfter})
		}
	}
}

func walletTransferLabel(l localization.Catalog, phase model.WalletTransferPhase) string {
	keys := [...]string{
		model.WalletTransferSending:   "wallet.send_testnet_sending",
		model.WalletTransferSubmitted: "wallet.send_testnet_submitted",
		model.WalletTransferUnknown:   "wallet.send_testnet_unknown",
		model.WalletTransferConfirmed: "wallet.send_testnet_confirmed",
		model.WalletTransferExpired:   "wallet.send_testnet_expired",
		model.WalletTransferReplaced:  "wallet.send_testnet_replaced",
		model.WalletTransferFailed:    "wallet.send_testnet_failed",
	}
	if phase == model.WalletTransferIdle || phase >= model.WalletTransferPhase(len(keys)) {
		return ""
	}
	return l.T(keys[phase])
}

func (p *walletPage) layoutTestnetTransfer(gtx layout.Context, l localization.Catalog, state model.WalletTransferState) layout.Dimensions {
	c := walletRowContent{
		title:    l.T("wallet.row_outgoing"),
		subtitle: walletTransferLabel(l, state.Phase),
		progress: state.NeedsCheck() || state.Phase == model.WalletTransferSending,
		failed:   state.Phase == model.WalletTransferExpired || state.Phase == model.WalletTransferReplaced || state.Phase == model.WalletTransferFailed,
	}
	if state.Recipient != "" {
		c.title = walletShortAddress(state.Recipient)
	}
	if state.Nanograms != 0 {
		c.amount = walletAmount(state.Nanograms, false)
	}
	switch {
	case state.TxHash != "" && p.activityAddress != "":
		p.transactionLinks = append(p.transactionLinks, walletTransactionLink{hash: state.TxHash, row: &p.transferRow.row})
		return p.layoutWalletRow(gtx, l, &p.transferRow.row, c, c.title)
	case state.NeedsCheck() && !state.Busy:
		return p.layoutWalletRow(gtx, l, &p.checkTransfer, c, l.T("wallet.send_testnet_check"))
	default:
		return p.layoutWalletRow(gtx.Disabled(), l, &p.transferRow.row, c, "")
	}
}
