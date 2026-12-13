// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/miniapps"
)

// A dApp a page of the Mini Apps browser asks to connect the wallet to is
// confirmed in a window of its own, like a login: the browser the page is
// open in covers the client's window, and a connect of the wallet is not
// to be missed behind it. The account's password unlocks the wallet's
// phrase, as the transfers' own path does; refusing the connect sends
// nothing, and the server lets the session expire.

// walletConnectAsk is one dApp connect a page asked for, waiting for the
// user's answer.
type walletConnectAsk struct {
	ask    miniapps.WalletConnect
	answer func(miniapps.WalletConnectAnswer)
}

// walletConnectDone is how a connect the user was asked about ended: the
// dApp is connected, or err says why it is not.
type walletConnectDone struct {
	dapp string
	err  error
}

// openWalletConnect asks the user to confirm the dApp connect in a window
// of its own, above the browser the page that asked is open in. The window
// is opened as tall as the dialog measures itself, before it is shown.
func (a *App) openWalletConnect(gtx layout.Context, ask walletConnectAsk) {
	w := a.mini
	if w == nil || a.openWindow == nil {
		if ask.answer != nil {
			ask.answer(miniapps.WalletConnectAnswer{})
		}
		return
	}
	// One window asks its user about one connect, not a queue of them; the
	// runner holds its own to one at a time, this covers the rest.
	w.mu.Lock()
	if w.connectOpen {
		w.mu.Unlock()
		if ask.answer != nil {
			ask.answer(miniapps.WalletConnectAnswer{})
		}
		return
	}
	w.connectOpen = true
	w.mu.Unlock()
	l := a.catalog()
	d := newWalletConnectDialog(ask, l)
	height := walletConnectHeight(gtx, d)
	growsTo := height
	// The dialog grows by a line when it says a password must be entered
	// first: the window grows with it, or the buttons are clipped.
	d.status = l.T("wallet.connect_need_password")
	growsTo = walletConnectHeight(gtx, d)
	d.status = ""
	a.openWindow(appwindow.Spec{
		Options: appwindow.Options{
			Title: l.T("wallet.connect_title"), Width: unit.Dp(480), Height: height,
			TopMost: true, QuitOnEscape: true,
			Locale: a.Locale(),
		},
		Build: func(w *appwindow.Window) appwindow.Content {
			x := &walletConnectWindow{w: w, app: a, d: d, growsTo: growsTo}
			a.mini.mu.Lock()
			a.mini.connectWin = w
			a.mini.mu.Unlock()
			return x
		},
		// Closing the window refuses the connect the user did not confirm:
		// the page is not left waiting.
		Closed: func() {
			d.decline()
			a.mini.mu.Lock()
			a.mini.connectOpen = false
			a.mini.connectWin = nil
			a.mini.mu.Unlock()
		},
	})
}

// walletConnectHeight lays the dialog of one connect ask out once,
// without showing it, and tells the height its window is to have: the
// window is not a form to scroll, and an empty end asks of nothing.
func walletConnectHeight(gtx layout.Context, d *walletConnectDialog) unit.Dp {
	macro := op.Record(gtx.Ops)
	saved := gtx.Constraints
	gtx.Constraints = layout.Constraints{
		Min: image.Pt(0, 0),
		Max: image.Pt(gtx.Dp(480)-gtx.Dp(24)*2, gtx.Dp(4096)),
	}
	// The widgets the dialog is made of ask of the frame what a drawn one
	// does; the password field among them.
	d.Update(gtx)
	dims := d.Layout(gtx)
	gtx.Constraints = saved
	macro.Stop() // measured, not drawn
	return unit.Dp(float32(dims.Size.Y+gtx.Dp(24)*2) / gtx.Metric.PxPerDp)
}
