// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// OAuth is how a site logs its visitor in with Telegram: the login widget
// of oauth.telegram.org, which the page embeds, asks the client for the
// login when it sees one (the oauth_request event), and the client answers
// with Telegram's url-auth (messages.requestUrlAuth and what follows it).
// The page that cannot reach the client links to t.me/oauth instead, which
// the client answers the same way; both are served here, by what Android's
// BotWebViewContainer does with them.

// oauthWidget is the site the login widget lives on, whose frame may ask
// for a login beside the page's own.
const oauthWidget = "https://oauth.telegram.org"

// authTimeout is how long the user may think about a login the page asked
// for: the page waits, as does the goroutine serving it.
const authTimeout = 10 * time.Minute

// loginDone is how a login the user was asked about ended: the site is
// logged in, or err says why it is not. It is what a test reads out of the
// Login hook.
type loginDone struct {
	site string
	err  error
}

// oauth serves a login the page asked for: the frame that asked, at the
// origin the browser told, for the tg://oauth link — which the page asks
// about first, empty, before it asks to log in. The widget of
// oauth.telegram.org may ask, embedded by the page, and so may the page
// itself — a Mini App logging its user into the site it belongs to;
// anything else is a page borrowing a login it did not embed, and is not
// answered.
func (a *run) oauth(frame, origin, link string) {
	if origin != oauthWidget && origin != a.app.PageOrigin() {
		return
	}
	// The page waits for the client's word before it shows what it can,
	// so it is told at once that this client can log in, as Android's
	// webview does, whatever it asked for.
	a.sendTo(frame, origin, "oauth_supported", `{"version":1}`)
	if link == "" {
		return
	}
	if !a.beginAuth() {
		return
	}
	go func() {
		defer crash.Recover("OAuth login", func(e *crash.Panic) {
			if a.r.ctx.Err() == nil && a.r.hooks.Failed != nil {
				a.r.hooks.Failed(e)
			}
		})
		defer a.endAuth()
		a.serveAuth(link, frame, origin, "", func(site string, result model.URLAuth) error {
			// What the widget does with the link is its own: it
			// finishes the login in the page that asked.
			if result.URL != "" {
				a.sendTo(frame, origin, "oauth_result_confirmed", `{"result_url":`+jsonString(result.URL)+"}")
			} else {
				a.sendTo(frame, origin, "oauth_result_confirmed", `{"result_url":null}`)
			}
			return nil
		})
	}()
}

// oauthLink serves a login the page linked to: the t.me/oauth link the
// widget shows when it cannot reach the client, which the browser opens
// like any link. back is the page to return to when the login is refused.
func (a *run) oauthLink(link, back string) {
	if !a.beginAuth() {
		return
	}
	go func() {
		defer crash.Recover("OAuth login", func(e *crash.Panic) {
			if a.r.ctx.Err() == nil && a.r.hooks.Failed != nil {
				a.r.hooks.Failed(e)
			}
		})
		defer a.endAuth()
		a.serveAuth(link, "", "", back, func(site string, result model.URLAuth) error {
			// The login finishes where the page can see it: the
			// window is opened on the link Telegram answered. One
			// the browser cannot open — the widget's own tgauth://,
			// for a login the widget asked for itself — is left
			// alone, the login made and the page where it was.
			if result.URL != "" && (strings.HasPrefix(result.URL, "https://") || strings.HasPrefix(result.URL, "http://")) {
				return a.navigate(result.URL)
			}
			return nil
		})
	}()
}

// serveAuth asks Telegram for the login, has the user confirm it, and hands
// the answer to finish, which tells the page or opens the window. back is
// where to return when the user refuses a linked login; empty is the page
// that asked (frame, origin).
func (a *run) serveAuth(link, frame, origin, back string, finish func(site string, result model.URLAuth) error) {
	if a.r.auth == nil {
		a.sendTo(frame, origin, "oauth_result_failed", "{}")
		return
	}
	// The login lives as long as the page that asked: the run's own
	// context ends it when the page's window dies, and the ask's time
	// bounds it beyond that.
	ctx, cancel := context.WithTimeout(a.ctx, authTimeout)
	defer cancel()

	// The widget's login names the page it is embedded in, which Telegram
	// binds it to; a linked one names none.
	pageOrigin := ""
	if frame != "" {
		pageOrigin = a.app.PageOrigin()
	}
	auth, err := a.r.auth.RequestURLAuth(ctx, link, pageOrigin)
	if err != nil {
		a.sendTo(frame, origin, "oauth_result_failed", "{}")
		a.login("", err)
		return
	}
	if auth.URL != "" {
		// Telegram logged the user in without asking.
		_ = finish("", auth)
		return
	}
	if auth.Request == nil {
		// Telegram leaves the link to be opened as it came; for the
		// widget that is nothing it can do, and for a linked one the
		// page it linked to is already open.
		a.sendTo(frame, origin, "oauth_result_failed", "{}")
		return
	}

	req := AuthorizeRequest{URLAuthRequest: *auth.Request, URL: link, Origin: origin}
	if a.r.hooks.Authorize == nil {
		_ = a.r.auth.DeclineURLAuth(ctx, link)
		a.sendTo(frame, origin, "oauth_result_failed", "{}")
		return
	}
	answer := make(chan Answer, 1)
	a.r.hooks.Authorize(req, func(a Answer) { answer <- a })
	var ans Answer
	select {
	case <-ctx.Done():
		if a.ctx.Err() == nil {
			// The ask's own time is out, as it was.
			return
		}
		// The page that asked is gone: the login is declined, the site
		// not left waiting, and the window asking of it is told so.
		declineCtx, declineCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer declineCancel()
		_ = a.r.auth.DeclineURLAuth(declineCtx, link)
		a.login(req.Domain, errPageGone)
		return
	case ans = <-answer:
	}
	if !ans.Allow {
		_ = a.r.auth.DeclineURLAuth(ctx, link)
		a.sendTo(frame, origin, "oauth_result_failed", "{}")
		if back != "" {
			_ = a.navigate(back)
		}
		return
	}
	result, err := a.r.auth.AcceptURLAuth(ctx, link, ans.Write, ans.Phone, ans.MatchCode)
	site := req.Domain
	if req.IsApp {
		site = req.VerifiedAppName
	}
	if err != nil {
		a.sendTo(frame, origin, "oauth_result_failed", "{}")
		a.login(site, err)
		return
	}
	if result.Request != nil {
		// Telegram asking again is not the flow's to repeat.
		a.sendTo(frame, origin, "oauth_result_failed", "{}")
		a.login(site, errors.New("Telegram asked to confirm the login again"))
		return
	}
	if err := finish(site, result); err != nil {
		a.login(site, err)
		return
	}
	a.login(site, nil)
}

// errPageGone is how a login ends when the page that asked for it is gone:
// the ask is over, and the window asking of it is told so.
var errPageGone = errors.New("the page that asked is gone")

// login tells of a login that ended, for the window to toast.
func (a *run) login(site string, err error) {
	if a.r.hooks.Login == nil || (site == "" && err == nil) {
		return
	}
	a.r.hooks.Login(site, err)
}

// beginAuth reports whether a login may be served now, and holds it to one
// at a time: a window asks its user about one login, not a queue of them.
func (a *run) beginAuth() bool {
	a.authMu.Lock()
	defer a.authMu.Unlock()
	if a.authing {
		return false
	}
	a.authing = true
	return true
}

func (a *run) endAuth() {
	a.authMu.Lock()
	a.authing = false
	a.authMu.Unlock()
}

// sendTo tells the frame that asked of the login, which must still be where
// it was; a page that moved on is not the one to answer.
func (a *run) sendTo(frame, origin, eventType, data string) {
	if frame == "" {
		return
	}
	ctx, cancel := context.WithTimeout(a.r.ctx, 10*time.Second)
	defer cancel()
	_ = a.app.SendTo(ctx, frame, origin, eventType, data)
}

// navigate opens the window's page on url.
func (a *run) navigate(url string) error {
	ctx, cancel := context.WithTimeout(a.r.ctx, 10*time.Second)
	defer cancel()
	return a.app.Navigate(ctx, url)
}

// oauthLinkOf tells the login link a page's navigation to url is, if it is
// one: the link the login widget shows when the page cannot reach the
// client, as a t.me/oauth link, or the same as a tg:// one. It is what
// Telegram Desktop makes of t.me/oauth, as its url handlers do, and what
// the widget itself asks with, tg://resolve.
func oauthLinkOf(u string) (link string, ok bool) {
	parsed, err := url.Parse(u)
	if err != nil {
		return "", false
	}
	switch {
	case (parsed.Host == "t.me" || parsed.Host == "telegram.me") && parsed.Path == "/oauth":
		token := parsed.Query().Get("startapp")
		if token == "" {
			return "", false
		}
		return "tg://resolve?domain=oauth&startapp=" + url.QueryEscape(token), true
	case parsed.Scheme == "tg" && parsed.Host == "oauth":
		token := parsed.Query().Get("token")
		if token == "" {
			return "", false
		}
		return u, true
	case parsed.Scheme == "tg" && parsed.Host == "resolve" && parsed.Query().Get("domain") == "oauth":
		if parsed.Query().Get("startapp") == "" {
			return "", false
		}
		return u, true
	}
	return "", false
}
