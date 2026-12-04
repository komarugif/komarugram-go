// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"gioui.org/layout"
	"gioui.org/op"

	"gio-mw/token"
	"gio-mw/widget/checkbox"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/miniapps"
)

// A login with Telegram, which a page of the Mini Apps browser asks for
// (internal/messenger/miniapps), is confirmed on a dialog of the history:
// what Telegram reports of the site, and what it would receive of the user.
// Telegram Desktop's UrlAuthBox asks the same of its user.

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
// logged in, or err says why it is not.
type loginDone struct {
	site string
	err  error
}

// authCode is one code the site shows on its login page, to pick from.
type authCode struct {
	code  string
	click surface
}

// openAuthorize asks the user to confirm the login ask, on the dialog the
// history shows while its page waits.
func (p *chatPage) openAuthorize(ask authAsk) {
	p.authReq = &ask.req
	p.authUser = ask.user
	p.authPhone = ask.phone
	p.authAnswer = ask.answer
	p.authPick = -1
	p.authCodes = nil
	for _, code := range ask.req.MatchCodes {
		p.authCodes = append(p.authCodes, authCode{code: code})
	}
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
	p.authBoxes = checkbox.NewCheckboxes(options, values, nil)
	p.authModal.Open()
}

// authDialog draws the login the user is asked to confirm, as linkDialog
// draws the link one.
func (p *chatPage) authDialog(gtx layout.Context, l localization.Catalog) {
	if p.authCancel.Clicked(gtx) {
		p.declineAuth()
	}
	if p.authBoxes != nil {
		p.authBoxes.Update(gtx)
	}
	for i := range p.authCodes {
		if p.authCodes[i].click.Clicked(gtx) {
			p.authPick = i
		}
	}
	if p.authLogin.Clicked(gtx) {
		code := ""
		if p.authPick >= 0 && p.authPick < len(p.authCodes) {
			code = p.authCodes[p.authPick].code
		}
		if len(p.authCodes) > 0 && code == "" {
			p.toast.Show(l.T("urlauth.pick_code"))
		} else {
			answer := miniapps.Answer{Allow: true, MatchCode: code}
			for _, v := range p.authBoxes.GetValues() {
				switch v {
				case "write":
					answer.Write = true
				case "phone":
					answer.Phone = true
				}
			}
			p.authModal.Close()
			if p.authAnswer != nil {
				p.authAnswer(answer)
				p.authAnswer = nil
			}
		}
	}
	shown := p.authModal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(480))
		return p.authModal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			req := p.authReq
			site := req.Domain
			if req.IsApp {
				if req.VerifiedAppName != "" {
					site = req.VerifiedAppName
				} else {
					site = l.T("urlauth.unverified_app")
				}
			}
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.Format("urlauth.title", map[string]string{"domain": site}), token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 2)
				}),
				vspace(8),
			}
			if p.authUser != "" {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.Format("urlauth.login_option", map[string]string{"user": p.authUser}), token.TypestyleBodyMedium, scheme(gtx).Surface.OnColor, 4)
				}))
			}
			accessKey := "urlauth.site_access"
			if req.IsApp {
				accessKey = "urlauth.app_access"
			}
			children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.T(accessKey), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 8)
			}))
			boxes := map[string]string{}
			if req.WriteAccess && req.BotName != "" {
				boxes["write"] = l.Format("urlauth.allow_messages", map[string]string{"bot": req.BotName})
			}
			if req.PhoneNumber {
				boxes["phone"] = l.Format("urlauth.share_phone", map[string]string{"phone": p.authPhone})
			}
			if len(boxes) > 0 {
				children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return p.authBoxes.Layout(gtx, boxes)
				}))
			}
			for _, row := range [][2]string{
				{l.T("urlauth.device"), req.Browser + ", " + req.Platform},
				{l.T("urlauth.ip"), req.IP},
				{l.T("urlauth.region"), req.Region},
			} {
				if row[1] == "" || row[1] == ", " {
					continue
				}
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, row[0]+": "+row[1], token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 2)
				}))
			}
			if len(p.authCodes) > 0 {
				children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("urlauth.pick_code"), token.TypestyleBodyMedium, scheme(gtx).Surface.OnColor, 4)
				}), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{}.Layout(gtx, codeButtons(p.authCodes, &p.authPick)...)
				}))
			}
			children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				// The buttons sit at the dialog's right end, as a
				// dialog's actions do.
				return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &p.authCancel, l.T("history.cancel"))
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &p.authLogin, l.T("urlauth.login")) }),
				)
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}, 20)
	})
	if !shown {
		p.authReq = nil
	}
}

// declineAuth refuses the login the dialog asks about: the page is told so,
// not left waiting for the user who closed the dialog.
func (p *chatPage) declineAuth() {
	p.authModal.Close()
	if p.authAnswer != nil {
		p.authAnswer(miniapps.Answer{})
		p.authAnswer = nil
	}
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
	var background, content token.MatColor
	if picked {
		background, content = scheme(gtx).Primary.Color, scheme(gtx).Primary.OnColor
	} else {
		background, content = scheme(gtx).SurfaceContainer, scheme(gtx).Surface.OnColor
	}
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return label(gtx, code, token.TypestyleLabelLarge, content, 1)
	})
	call := macro.Stop()
	style := surfaceStyle{radius: gtx.Dp(14), background: background, content: content, button: code}
	s.Layout(gtx, dims.Size, style, func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return dims
	})
	return dims
}
