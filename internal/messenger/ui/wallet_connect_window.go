// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"gio-mw/defaults"
	"gio-mw/exp/appearance"
	"gio-mw/token"
	"gio-mw/widget/toggle"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/miniapps"
)

// walletConnectDialog draws one dApp connect the user is asked to confirm:
// the dApp the server's manifest names, the wallet it would see, the proof
// it asks for, and the account password that unlocks the wallet's phrase.
// It answers the ask once, however it ends.
type walletConnectDialog struct {
	ask      walletConnectAsk
	l        localization.Catalog
	password *textField
	connect  surface
	cancel   surface
	// keep is the choice of keeping the session key in the account's
	// encrypted database, offered when the store says it can be kept.
	keep      *toggle.Toggle[string]
	keepAbout string
	// status is what the last click did, when the connect could not go on;
	// answered is whether the ask was answered.
	status   string
	answered bool
}

func newWalletConnectDialog(ask walletConnectAsk, l localization.Catalog) *walletConnectDialog {
	d := &walletConnectDialog{
		ask: ask, l: l,
		password: newTextField('•', ""),
	}
	if ask.ask.KeepAvailable {
		d.keep = toggle.NewToggle([]string{"keep"}, nil, func([]string) {})
		d.keepAbout = l.T("wallet.connect_keep_about")
	}
	return d
}

// Update takes what the user did. Answering the ask ends it; the window
// carrying the dialog is closed by whoever learns of that.
func (d *walletConnectDialog) Update(gtx layout.Context) {
	if d.cancel.click.Clicked(gtx) {
		d.decline()
	}
	// What the last click asked of nothing does not stay said while the
	// user types what it asked for.
	if d.status != "" && d.password.editor.Len() > 0 {
		d.status = ""
	}
	entered := d.password.Submitted(gtx)
	if !d.answered && d.connect.click.Clicked(gtx) || entered && !d.answered {
		if d.password.editor.Len() == 0 {
			d.status = d.l.T("wallet.connect_need_password")
			return
		}
		var password bytes.Buffer
		password.Grow(d.password.editor.Len())
		_, _ = d.password.editor.WriteTo(&password)
		d.password.Clear()
		// The password the answer carries is the runner's to clear once
		// the store is done with it; the dialog holds it no longer. The
		// session key is kept when the user chose to keep it.
		keep := d.keep != nil && len(d.keep.GetValues()) > 0
		d.answer(miniapps.WalletConnectAnswer{Allow: true, Password: password.Bytes(), KeepKey: keep})
	}
}

// answer hands the decision to the runner, once.
func (d *walletConnectDialog) answer(a miniapps.WalletConnectAnswer) {
	if d.answered {
		return
	}
	d.answered = true
	if d.ask.answer != nil {
		d.ask.answer(a)
	}
}

// decline refuses the connect, as closing the window does: nothing is
// sent, and the page is not left waiting.
func (d *walletConnectDialog) decline() {
	d.answer(miniapps.WalletConnectAnswer{})
}

// Layout draws the connect the user is asked to confirm.
func (d *walletConnectDialog) Layout(gtx layout.Context) layout.Dimensions {
	gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(480))
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, d.l.T("wallet.connect_title"), token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 2)
		}),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, d.l.Format("wallet.connect_text", map[string]string{"dapp": d.ask.ask.Dapp, "domain": d.ask.ask.Domain}), token.TypestyleBodyMedium, scheme(gtx).Surface.OnColor, 4)
		}),
	}
	if d.ask.ask.Address != "" {
		children = append(children, vspace(8),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, d.l.T("wallet.connect_address"), token.TypestyleLabelMedium, scheme(gtx).SurfaceVariant.OnColor, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, d.ask.ask.Address, token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 2)
			}))
	}
	if d.ask.ask.Proof {
		children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, d.l.T("wallet.connect_proof"), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 4)
		}))
	}
	if d.keep != nil {
		children = append(children, vspace(12),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return d.keep.Layout(gtx, map[string]string{"keep": d.l.T("wallet.connect_keep")})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, d.keepAbout, token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 2)
			}))
	}
	children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return d.password.Layout(gtx, d.l.T("wallet.connect_password"), d.status != "" && d.password.editor.Len() == 0)
	}))
	if d.status != "" {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, d.status, token.TypestyleBodyMedium, scheme(gtx).Error.Color, 2)
		}))
	}
	children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		// The buttons sit at the dialog's right end, as a dialog's actions
		// do.
		return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return textButton(gtx, &d.cancel, d.l.T("history.cancel"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return textButton(gtx, &d.connect, d.l.T("wallet.connect"))
			}),
		)
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// walletConnectWindow is the connect confirmation in a window of its own,
// over the browser the page that asked is open in.
type walletConnectWindow struct {
	w   *appwindow.Window
	app *App
	d   *walletConnectDialog
	// growsTo is the height the window takes when the dialog says a
	// password must be entered first, as it was measured with it.
	growsTo unit.Dp
	grownTo bool
	focused bool
	// theme follows the application's, as the host was last told it: the
	// dialog depends on nothing from the main window's content.
	theme      *token.Theme
	themeFonts uint64
	dark       bool
}

func (x *walletConnectWindow) Theme(gtx layout.Context) *token.Theme {
	mode := x.app.themeMode()
	dark := mode == themeDark || mode == themeAuto && x.w.Appearance.Scheme() == appearance.Dark
	if v := defaults.FontsVersion(); x.theme == nil || v != x.themeFonts || dark != x.dark {
		x.themeFonts, x.dark = v, dark
		x.theme = defaults.NewTheme(gtx, appColors{}.scheme(dark))
	}
	x.w.SetFrameDark(dark)
	x.w.SetFrameColor(x.theme.Scheme.Surface.Color.AsNRGBA())
	return x.theme
}

func (x *walletConnectWindow) Update(gtx layout.Context) {
	if !x.focused {
		// The password is what the dialog asks for: the field is focused,
		// as the modal dialogs focus their own.
		x.focused = true
		x.d.password.Focus(gtx)
	}
	x.d.Update(gtx)
	if x.d.answered {
		x.w.Perform(system.ActionClose)
		return
	}
	if x.d.status != "" && !x.grownTo {
		x.grownTo = true
		x.w.Option(app.Size(unit.Dp(480), x.growsTo))
	}
}

func (x *walletConnectWindow) Layout(gtx layout.Context) {
	paint.Fill(gtx.Ops, scheme(gtx).Surface.Color.AsNRGBA())
	layout.UniformInset(unit.Dp(24)).Layout(gtx, x.d.Layout)
}
