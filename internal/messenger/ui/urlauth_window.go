// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"gio-mw/defaults"
	"gio-mw/exp/appearance"
	"gio-mw/token"
	"gio-mw/widget/checkbox"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/miniapps"
)

// A login with Telegram that a page of the Mini Apps browser asks for
// (internal/messenger/miniapps) is confirmed in a window of its own, above
// the others: the browser the page is open in covers the client's window,
// and a login asked for is not to be missed behind it. The window stands the
// way the crash dialog's does; what it asks is what Telegram Desktop's
// UrlAuthBox asks of its user.

// authorizeDialog draws one login the user is asked to confirm: what
// Telegram reports of the site, and what it would receive of the user. It
// answers the ask once, however it ends.
type authorizeDialog struct {
	ask    authAsk
	l      localization.Catalog
	boxes  *checkbox.Checkboxes[string]
	codes  []authCode
	pick   int
	login  surface
	cancel surface
	// status is what the last click did, when the login could not go on;
	// answered is whether the ask was answered.
	status   string
	answered bool
}

// newAuthorizeDialog makes the dialog of one login ask. The user is the
// account's own name and phone its number, as the dialog shows them.
func newAuthorizeDialog(ask authAsk, l localization.Catalog) *authorizeDialog {
	d := &authorizeDialog{ask: ask, l: l, pick: -1}
	// Only what the site asked for is offered, and the checkbox is made of
	// exactly that: its labels must name every option, or it panics. The
	// bot's messages are allowed the way Telegram's boxes have it; the
	// phone number is the user's to give.
	var options, values []string
	if ask.req.WriteAccess && ask.req.BotName != "" {
		options = append(options, "write")
		values = append(values, "write")
	}
	if ask.req.PhoneNumber {
		options = append(options, "phone")
	}
	d.boxes = checkbox.NewCheckboxes(options, values, nil)
	for _, code := range ask.req.MatchCodes {
		d.codes = append(d.codes, authCode{code: code})
	}
	return d
}

// site names whom the login is for, as the window's title and heading do.
func (d *authorizeDialog) site() string {
	site := d.ask.req.Domain
	if d.ask.req.IsApp {
		if d.ask.req.VerifiedAppName != "" {
			site = d.ask.req.VerifiedAppName
		} else {
			site = d.l.T("urlauth.unverified_app")
		}
	}
	return site
}

// Update takes what the user did. Answering the ask ends it; the window
// carrying the dialog is closed by whoever learns of that.
func (d *authorizeDialog) Update(gtx layout.Context) {
	if d.cancel.click.Clicked(gtx) {
		d.decline()
	}
	if d.boxes != nil {
		d.boxes.Update(gtx)
	}
	for i := range d.codes {
		if d.codes[i].click.Clicked(gtx) {
			d.pick = i
		}
	}
	if !d.answered && d.login.click.Clicked(gtx) {
		code := ""
		if d.pick >= 0 && d.pick < len(d.codes) {
			code = d.codes[d.pick].code
		}
		if len(d.codes) > 0 && code == "" {
			d.status = d.l.T("urlauth.pick_code")
			return
		}
		answer := miniapps.Answer{Allow: true, MatchCode: code}
		for _, v := range d.boxes.GetValues() {
			switch v {
			case "write":
				answer.Write = true
			case "phone":
				answer.Phone = true
			}
		}
		d.answer(answer)
	}
}

// answer hands the decision to the runner, once.
func (d *authorizeDialog) answer(a miniapps.Answer) {
	if d.answered {
		return
	}
	d.answered = true
	if d.ask.answer != nil {
		d.ask.answer(a)
	}
}

// decline refuses the login, as closing the window does: the page is not left
// waiting for a user who looked away.
func (d *authorizeDialog) decline() {
	d.answer(miniapps.Answer{})
}

// Layout draws the login the user is asked to confirm.
func (d *authorizeDialog) Layout(gtx layout.Context) layout.Dimensions {
	req := d.ask.req
	gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(480))
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, d.l.Format("urlauth.title", map[string]string{"domain": d.site()}), token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 2)
		}),
		vspace(8),
	}
	if d.ask.user != "" {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, d.l.Format("urlauth.login_option", map[string]string{"user": d.ask.user}), token.TypestyleBodyMedium, scheme(gtx).Surface.OnColor, 4)
		}))
	}
	accessKey := "urlauth.site_access"
	if req.IsApp {
		accessKey = "urlauth.app_access"
	}
	children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return label(gtx, d.l.T(accessKey), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 8)
	}))
	boxes := map[string]string{}
	if req.WriteAccess && req.BotName != "" {
		boxes["write"] = d.l.Format("urlauth.allow_messages", map[string]string{"bot": req.BotName})
	}
	if req.PhoneNumber {
		boxes["phone"] = d.l.Format("urlauth.share_phone", map[string]string{"phone": d.ask.phone})
	}
	if len(boxes) > 0 {
		children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return d.boxes.Layout(gtx, boxes)
		}))
	}
	for _, row := range [][2]string{
		{d.l.T("urlauth.device"), req.Browser + ", " + req.Platform},
		{d.l.T("urlauth.ip"), req.IP},
		{d.l.T("urlauth.region"), req.Region},
	} {
		if row[1] == "" || row[1] == ", " {
			continue
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, row[0]+": "+row[1], token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 2)
		}))
	}
	if len(d.codes) > 0 {
		children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, d.l.T("urlauth.pick_code"), token.TypestyleBodyMedium, scheme(gtx).Surface.OnColor, 4)
		}), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx, codeButtons(d.codes, &d.pick)...)
		}))
	}
	if d.status != "" {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, d.status, token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 2)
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
				return textButton(gtx, &d.login, d.l.T("urlauth.login"))
			}),
		)
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// authorizeWindow is the login confirmation in a window of its own, over the
// browser the page that asked is open in. It is the panic dialog's way of
// being seen: a window nothing covers. The window is opened as tall as the
// dialog measured itself, and grows to growsTo when the dialog says what the
// user must do first.
type authorizeWindow struct {
	w   *appwindow.Window
	app *App
	d   *authorizeDialog
	// growsTo is the height the dialog takes with its status line, grownTo
	// whether it already did.
	growsTo unit.Dp
	grownTo bool
	// theme follows the application's, as the host was last told it: the
	// dialog depends on nothing from the main window's content.
	theme      *token.Theme
	themeFonts uint64
	dark       bool
}

func (x *authorizeWindow) Theme(gtx layout.Context) *token.Theme {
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

func (x *authorizeWindow) Update(gtx layout.Context) {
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

func (x *authorizeWindow) Layout(gtx layout.Context) {
	paint.Fill(gtx.Ops, scheme(gtx).Surface.Color.AsNRGBA())
	layout.UniformInset(unit.Dp(24)).Layout(gtx, x.d.Layout)
}

// codeButtons lays the codes the site shows out as buttons to pick one of:
// the one picked in the primary color, the rest on the surface's own.
func codeButtons(codes []authCode, pick *int) []layout.FlexChild {
	var children []layout.FlexChild
	for i := range codes {
		i := i
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return codeChip(gtx, &codes[i].click, codes[i].code, *pick == i)
		}), layout.Rigid(layout.Spacer{Width: 4}.Layout))
	}
	return children
}

// codeChip draws one code the site shows, a button to pick it.
func codeChip(gtx layout.Context, s *surface, code string, picked bool) layout.Dimensions {
	return choiceChip(gtx, s, code, picked, nil)
}

func choiceChip(gtx layout.Context, s *surface, title string, picked bool, leading layout.Widget) layout.Dimensions {
	var background, content token.MatColor
	if picked {
		background, content = scheme(gtx).Primary.Color, scheme(gtx).Primary.OnColor
	} else {
		background, content = scheme(gtx).SurfaceContainer, scheme(gtx).Surface.OnColor
	}
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		text := func(gtx layout.Context) layout.Dimensions {
			return label(gtx, title, token.TypestyleLabelLarge, content, 1)
		}
		if leading == nil {
			return text(gtx)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Rigid(leading), layout.Rigid(layout.Spacer{Width: 5}.Layout), layout.Rigid(text))
	})
	call := macro.Stop()
	style := surfaceStyle{radius: gtx.Dp(14), background: background, content: content, button: title}
	s.Layout(gtx, dims.Size, style, func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return dims
	})
	return dims
}
