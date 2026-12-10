// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// The wallet a dApp connects through TON Connect: a page of the Mini Apps
// browser (fragment.com, gram.org) opens a connect link — `tc://connect`,
// `ton://connect`, `tg://ton-connect`, or its portable form
// `t.me/sendgrams?startapp=tonconnect-…` — and the client serves it, the
// way Telegram Desktop's and Android's URL handlers do and WebK's
// internalLinkProcessor does. The ask inside the link is what tdesktop's
// ParseTonConnectLink accepts and webk's tonConnectWire checks.

// maxConnectQuery is the longest query a link a dApp makes carries; a
// longer one is no link a dApp makes.
const maxConnectQuery = 8192

// walletConnectLinkOf tells whether a page's navigation to raw is a dApp's
// connect ask, and the ask it carries with where to return the page when
// the connect is done. The ret is empty when the page stays where it is:
// "back", "none", or no valid target.
func walletConnectLinkOf(raw string) (model.WalletConnectLink, string, bool) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return model.WalletConnectLink{}, "", false
	}
	query := ""
	switch {
	case strings.EqualFold(parsed.Scheme, "tc"),
		strings.EqualFold(parsed.Scheme, "ton"):
		// tc://connect and ton://connect are the wallet's own; tc://
		// tonconnect is what the TON Connect SDK writes.
		name := strings.ToLower(strings.Trim(parsed.Host+parsed.Path, "/"))
		if name != "connect" && name != "tonconnect" {
			return model.WalletConnectLink{}, "", false
		}
		query = parsed.RawQuery
	case strings.EqualFold(parsed.Scheme, "tg"):
		// tg://ton-connect, or the portable form the SDK's link handler
		// makes of t.me/sendgrams.
		switch name := strings.ToLower(strings.Trim(parsed.Host+parsed.Path, "/")); name {
		case "ton-connect":
			query = parsed.RawQuery
		case "sendgrams", "resolve":
			if !strings.EqualFold(parsed.Query().Get("domain"), "sendgrams") && name == "resolve" {
				return model.WalletConnectLink{}, "", false
			}
			query = connectAskQuery(parsed.RawQuery, parsed.Query().Get("startapp"))
		default:
			return model.WalletConnectLink{}, "", false
		}
	case parsed.Host == "t.me" || parsed.Host == "telegram.me":
		if !strings.EqualFold(strings.Trim(parsed.Path, "/"), "sendgrams") {
			return model.WalletConnectLink{}, "", false
		}
		query = connectAskQuery(parsed.RawQuery, parsed.Query().Get("startapp"))
	default:
		return model.WalletConnectLink{}, "", false
	}
	if strings.HasPrefix(query, "tonconnect-") {
		// The connect query squeezed into a start parameter: "--" stands
		// for "%", "__" for "=", "-" for "&", undone in that order, as
		// the SDK writes it.
		query = strings.ReplaceAll(query, "--", "%")
		query = strings.ReplaceAll(query, "__", "=")
		query = strings.ReplaceAll(query, "-", "&")
	} else if strings.HasPrefix(query, "tonconnect") {
		// t.me/sendgrams?startapp=tonconnect-… without the dash is what
		// the squeezed form never is; a plain "tonconnect" carries no ask.
		return model.WalletConnectLink{}, "", false
	}
	return parseConnectQuery(query)
}

// connectAskQuery picks the connect ask out of a sendgrams link's
// parameters: the start parameter's squeezed form when it carries one, or
// the query's own fields when the link carries those — the SDK's web
// form does — and a transfer link has neither.
func connectAskQuery(raw, startapp string) string {
	if strings.HasPrefix(startapp, "tonconnect") {
		return startapp
	}
	return raw
}

// parseConnectQuery validates the connect ask a link's query carries:
// version 2, the dApp's id, its manifest and the items it asks for. The
// only network this wallet is on is the mainnet.
func parseConnectQuery(query string) (model.WalletConnectLink, string, bool) {
	if len(query) == 0 || len(query) > maxConnectQuery {
		return model.WalletConnectLink{}, "", false
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		return model.WalletConnectLink{}, "", false
	}
	if values.Get("v") != "2" {
		return model.WalletConnectLink{}, "", false
	}
	link := model.WalletConnectLink{
		DappClientID: values.Get("id"),
		ManifestURL:  "",
		TraceID:      values.Get("trace_id"),
	}
	ret := retTarget(values.Get("ret"))
	request := values.Get("r")
	if request == "" {
		// A link without its ask is the wallet's wakeup for a request it
		// already serves elsewhere; the connect is not ours to wake.
		return model.WalletConnectLink{}, "", false
	}
	if !isClientID(link.DappClientID) {
		return model.WalletConnectLink{}, "", false
	}
	var ask struct {
		ManifestURL string `json:"manifestUrl"`
		Network     string `json:"network"`
		Items       []struct {
			Name    string `json:"name"`
			Payload string `json:"payload"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(request), &ask); err != nil {
		return model.WalletConnectLink{}, "", false
	}
	if ask.Network != "" && ask.Network != "-239" {
		return model.WalletConnectLink{}, "", false
	}
	manifest, err := url.Parse(ask.ManifestURL)
	if err != nil || manifest.Scheme != "https" || manifest.Host == "" ||
		manifest.User != nil || manifest.Host != strings.ToLower(manifest.Host) {
		return model.WalletConnectLink{}, "", false
	}
	var address bool
	seen := map[string]bool{}
	for _, item := range ask.Items {
		if seen[item.Name] {
			return model.WalletConnectLink{}, "", false
		}
		seen[item.Name] = true
		switch item.Name {
		case "ton_addr":
			address = true
		case "ton_proof":
			if link.ProofPayload != "" || item.Payload == "" {
				return model.WalletConnectLink{}, "", false
			}
			link.ProofPayload = item.Payload
		default:
			return model.WalletConnectLink{}, "", false
		}
	}
	if !address {
		return model.WalletConnectLink{}, "", false
	}
	link.ManifestURL = ask.ManifestURL
	return link, ret, true
}

// isClientID tells whether id is a dApp's client id: 64 hex characters.
func isClientID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, c := range id {
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' {
			continue
		}
		return false
	}
	return true
}

// retTarget is where to return the page when the connect is done: an
// https URL of the dApp's own, or nothing. Anything else a dApp names is
// refused, as tdesktop's and Android's ret rules do.
func retTarget(ret string) string {
	if ret == "" || ret == "back" || ret == "none" {
		return ""
	}
	parsed, err := url.Parse(ret)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return ""
	}
	return ret
}

// walletConnect serves the connect a page asked for: the session the store
// opens asks the user, and the answer completes it, the page returned to
// where the link named. One ask is served at a time, the login's own
// mutex held too: a window asks its user of one thing, not a queue.
func (a *run) walletConnect(link model.WalletConnectLink, ret string) {
	if a.r.connect == nil || a.r.hooks.ConnectWallet == nil {
		return
	}
	if !a.beginAuth() {
		return
	}
	go func() {
		defer crash.Recover("TON Connect", func(e *crash.Panic) {
			if a.r.ctx.Err() == nil && a.r.hooks.Failed != nil {
				a.r.hooks.Failed(e)
			}
		})
		defer a.endAuth()
		// The connect lives as long as the page that asked: the run's own
		// context ends it when the page's window dies, and the ask's
		// time bounds it beyond that.
		ctx, cancel := context.WithTimeout(a.ctx, authTimeout)
		defer cancel()
		prompt, err := a.r.connect.WalletConnectSession(ctx, link)
		if err != nil {
			// The page dying under its own connect is not a failure
			// the user is to hear of; the ask is over with the page.
			if a.ctx.Err() == nil && a.r.ctx.Err() == nil && a.r.hooks.Failed != nil {
				a.r.hooks.Failed(err)
			}
			return
		}
		answer := make(chan WalletConnectAnswer, 1)
		a.r.hooks.ConnectWallet(WalletConnect{WalletConnectPrompt: prompt, Ret: ret}, func(ans WalletConnectAnswer) { answer <- ans })
		select {
		case <-ctx.Done():
			// The window is gone or the user never answered: the session
			// is closed the same way, the store declining on a context
			// of its own.
			_ = a.r.connect.WalletConnectDecline(context.Background(), prompt)
			if a.ctx.Err() == nil || a.r.ctx.Err() != nil {
				// The ask's own time is out, or the client itself is
				// closing: nothing to tell the user of.
				return
			}
			// The page that asked is gone: the ask is over, and the
			// window asking of it closes with this word.
			if a.r.hooks.Connected != nil {
				a.r.hooks.Connected(prompt.Dapp, errConnectPageGone)
			}
			return
		case ans := <-answer:
			if !ans.Allow {
				// The session the server holds is closed, so the dApp
				// is not left waiting for a wallet that is gone; its
				// failure to close — the dApp closed it first, or
				// another window took it — is not the user's to hear.
				if err := a.r.connect.WalletConnectDecline(ctx, prompt); err != nil && a.r.ctx.Err() == nil {
					a.r.hooks.Failed(err)
				}
				a.returnFromConnect(ret)
				return
			}
			err := a.r.connect.WalletConnectAnswer(ctx, prompt, ans.Password, ans.KeepKey)
			// The password is the store's no longer, whatever it
			// answered.
			clear(ans.Password)
			if err != nil {
				if a.r.ctx.Err() == nil && a.r.hooks.Failed != nil {
					a.r.hooks.Failed(err)
				}
				return
			}
			if a.r.hooks.Connected != nil && a.r.ctx.Err() == nil {
				a.r.hooks.Connected(prompt.Dapp, nil)
			}
			a.returnFromConnect(ret)
		}
	}()
}

// errConnectPageGone is how a connect ends when the page that asked for it
// is gone: the ask is over, and the window asking of it is told so.
var errConnectPageGone = errors.New("the page that asked is gone")

// returnFromConnect takes the page back to where the connect link named.
func (a *run) returnFromConnect(ret string) {
	if ret == "" {
		return
	}
	_ = a.navigate(ret)
}
