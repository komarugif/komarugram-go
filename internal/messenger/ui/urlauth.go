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

// A login with Telegram, which a page of the Mini Apps browser asks for
// (internal/messenger/miniapps), is confirmed in a window of its own
// (urlauth_window.go), above the browser the page is open in. What Telegram
// reports of the site, and what it would receive of the user, is what
// Telegram Desktop's UrlAuthBox asks of its user.

// authAsk is one login a page asked for, waiting for the user's answer.
// user is the account's own name and phone its number, as the dialog shows
// them.
type authAsk struct {
	req    miniapps.AuthorizeRequest
	user   string
	phone  string
	answer func(miniapps.Answer)
}

// loginDone is how a login the user was asked about ended: the site is
// logged in, or err says why it is not. It is what a test reads out of the
// Login hook.
type loginDone struct {
	site string
	err  error
}

// authCode is one code the site shows on its login page, to pick from.
type authCode struct {
	code  string
	click surface
}

// openAuthorize asks the user to confirm the login ask in a window of its
// own, above the browser the page that asked is open in: the client's own
// window, where the ask was asked before, hides behind the browser, and a
// login is not to be missed. The window is opened as tall as the dialog
// asks to be, measured here rather than shown at a guess.
func (a *App) openAuthorize(gtx layout.Context, ask authAsk) {
	w := a.mini
	if w == nil || a.openWindow == nil {
		if ask.answer != nil {
			ask.answer(miniapps.Answer{})
		}
		return
	}
	// One window asks its user about one login, not a queue of them; the
	// runner holds its own to one at a time, this covers the rest.
	w.mu.Lock()
	if w.authOpen {
		w.mu.Unlock()
		if ask.answer != nil {
			ask.answer(miniapps.Answer{})
		}
		return
	}
	w.authOpen = true
	w.mu.Unlock()
	l := a.catalog()
	d := newAuthorizeDialog(ask, l)
	height := authorizeHeight(gtx, d)
	growsTo := height
	if len(d.codes) > 0 {
		// The dialog grows by a line when it says a code must be picked
		// first: the window grows with it.
		d.status = l.T("urlauth.pick_code")
		growsTo = authorizeHeight(gtx, d)
		d.status = ""
	}
	a.openWindow(appwindow.Spec{
		Options: appwindow.Options{
			Title: l.Format("urlauth.title", map[string]string{"domain": d.site()}),
			Width: unit.Dp(480), Height: height,
			TopMost: true, QuitOnEscape: true,
			Locale: a.Locale(),
		},
		Build: func(w *appwindow.Window) appwindow.Content {
			x := &authorizeWindow{w: w, app: a, d: d, growsTo: growsTo}
			a.mini.mu.Lock()
			a.mini.authWin = w
			a.mini.mu.Unlock()
			return x
		},
		// Closing the window refuses the login the user did not confirm:
		// the page is not left waiting.
		Closed: func() {
			d.decline()
			a.mini.mu.Lock()
			a.mini.authOpen = false
			a.mini.authWin = nil
			a.mini.mu.Unlock()
		},
	})
}

// authorizeHeight lays the dialog of one login ask out once, without
// showing it, and tells the height its window is to have: the window is
// not a form to scroll, and an empty end asks of nothing.
func authorizeHeight(gtx layout.Context, d *authorizeDialog) unit.Dp {
	macro := op.Record(gtx.Ops)
	saved := gtx.Constraints
	gtx.Constraints = layout.Constraints{
		Min: image.Pt(0, 0),
		Max: image.Pt(gtx.Dp(480)-gtx.Dp(24)*2, gtx.Dp(4096)),
	}
	// The widgets the dialog is made of ask of the frame what a drawn one
	// does, the checkbox among them: its Layout is not to come before an
	// Update of its own.
	d.Update(gtx)
	dims := d.Layout(gtx)
	gtx.Constraints = saved
	macro.Stop() // measured, not drawn
	return unit.Dp(float32(dims.Size.Y+gtx.Dp(24)*2) / gtx.Metric.PxPerDp)
}
