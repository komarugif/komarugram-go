// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"

	"gio-mw/token"

	"gioui.org/io/system"
	"gioui.org/layout"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/miniapps"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/pkg/miniapp"
)

// Mini Apps are opened by their bots' buttons: a WebView button under a
// message or in a keyboard, or the menu button beside the composer. They run
// in the user's Chromium (internal/messenger/miniapps); what happens to one
// while it runs comes back to the window through webApps.

// webApps is the window's Mini Apps.
type webApps struct {
	runner *miniapps.Runner
	// account names whose apps share a profile.
	account func() string
	// me is the account's own profile, as a login's dialog shows it.
	me func() model.Profile

	mu sync.Mutex
	// shown are the apps to open a window for, which lie in it on Android;
	// see webapp_window.go. links, failure, auths and logins are what the runner's goroutines ask
	// the window to show on its next frame.
	inline  *miniapps.InlineRequest
	shown   []*miniapps.Shown
	asks    []*miniapps.Question
	links   []string
	failure error
	auths   []authAsk
	logins  []loginDone
	// authOpen is whether a login's confirmation window is open, and authWin
	// that window, which closes with the account's own.
	authOpen bool
	authWin  *appwindow.Window
	// connects and connected are the dApp connects the runner's goroutines
	// ask the window to show on its next frame.
	connects  []walletConnectAsk
	connected []walletConnectDone
	// connectOpen is whether a connect's confirmation window is open, and
	// connectWin that window, which closes with the account's own.
	connectOpen bool
	connectWin  *appwindow.Window

	// windows are the apps shown in the client's window, or put away, whose
	// bar is away; of the window's goroutine. again is the one to show once
	// the user has answered about its message in the main window.
	windows []*miniAppWindow
	away    awayApp
	again   *miniAppWindow
	// full is whether the app shown has the whole screen.
	full bool
}

// MiniAppRoot is where the browser profiles of Mini Apps and of the sites
// shown in the window are kept, "" when the system tells no directory.
func MiniAppRoot() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "komarugram-go", "miniapp")
}

// initMiniApps makes the window's runner, if the store can ask for Mini Apps.
func (a *App) initMiniApps(store model.Store, storage func() miniapp.Storage, account func() string) {
	source, ok := store.(model.WebViewStore)
	if !ok {
		return
	}
	w := &webApps{account: account, me: store.Me}
	w.runner = miniapps.New(source, miniapps.Hooks{
		Inline: func(req miniapps.InlineRequest) {
			w.mu.Lock()
			if w.inline == nil {
				w.inline = &req
				// A minimized window may not draw another frame until raised.
				a.window.PerformLater(system.ActionRaise)
			} else if req.Result != nil {
				req.Result <- "USER_DECLINED"
			}
			w.mu.Unlock()
			a.window.Invalidate()
		},
		Show: func(page *miniapps.Shown) func() {
			w.mu.Lock()
			w.shown = append(w.shown, page)
			w.mu.Unlock()
			a.window.Invalidate()
			return a.window.Invalidate
		},
		Ask: func(q *miniapps.Question) {
			w.mu.Lock()
			w.asks = append(w.asks, q)
			w.mu.Unlock()
			a.window.Invalidate()
		},
		Link: func(link string) {
			w.mu.Lock()
			w.links = append(w.links, link)
			w.mu.Unlock()
			a.window.Invalidate()
		},
		Failed: func(err error) {
			w.mu.Lock()
			w.failure = err
			w.mu.Unlock()
			a.window.Invalidate()
		},
		Authorize: func(req miniapps.AuthorizeRequest, answer func(miniapps.Answer)) {
			ask := authAsk{req: req, answer: answer}
			if w.me != nil {
				ask.user, ask.phone = w.me().Name(), w.me().Phone
			}
			w.mu.Lock()
			w.auths = append(w.auths, ask)
			w.mu.Unlock()
			a.window.Invalidate()
		},
		Login: func(site string, err error) {
			w.mu.Lock()
			w.logins = append(w.logins, loginDone{site: site, err: err})
			w.mu.Unlock()
			a.window.Invalidate()
		},
		ConnectWallet: func(ask miniapps.WalletConnect, answer func(miniapps.WalletConnectAnswer)) {
			w.mu.Lock()
			w.connects = append(w.connects, walletConnectAsk{ask: ask, answer: answer})
			w.mu.Unlock()
			a.window.Invalidate()
		},
		Connected: func(dapp string, err error) {
			w.mu.Lock()
			w.connected = append(w.connected, walletConnectDone{dapp: dapp, err: err})
			w.mu.Unlock()
			a.window.Invalidate()
		},
	}, storage, MiniAppRoot())
	a.mini = w
}

// launchWebApp opens the Mini App that req asks for; button is the text of the
// keyboard button it came from.
func (a *App) launchWebApp(gtx layout.Context, p *chatPage, req model.WebViewRequest, button string) {
	w := a.mini
	if w == nil {
		return
	}
	l := a.catalog()
	if !miniapps.Available() {
		if p != nil {
			p.toast.Show(l.T("miniapp.no_browser"))
		} else {
			a.toast.Show(l.T("miniapp.no_browser"))
		}
		return
	}
	// The app is the bot's, and its button may say no more than "Open".
	title := button
	for _, c := range a.store.Chats() {
		if req.Bot != 0 && c.ID == req.Bot {
			title = l.ChatTitle(c)
		}
	}
	if title == "" {
		title = l.T("miniapp.title")
	}
	account := ""
	if w.account != nil {
		account = w.account()
	}
	w.runner.Open(miniapps.Launch{Request: req, Button: button, Account: account,
		Title: title, Silent: l.T("miniapp.silent"), NewTab: l.T("miniapp.new_tab"),
		Words: miniapps.Words{OK: "OK", Close: l.T("window.close"), Cancel: l.T("history.cancel")}}, webAppTheme(gtx))
}

// openTrustedSite opens link in the browser the Mini Apps run in, if its
// site is one the user trusted. It reports false when it is not, or there
// is no browser to open it in, and the caller opens it in the user's own
// instead.
func (a *App) openTrustedSite(link string) bool {
	w := a.mini
	if w == nil || !miniapps.SitesAvailable() {
		return false
	}
	if !miniapps.TrustedSite(link, a.preferences.Global().TrustedSites) {
		return false
	}
	account := ""
	if w.account != nil {
		account = w.account()
	}
	w.runner.OpenSite(link, account)
	return true
}

// siteBrowser reports whether there is a browser to open a site in, as the
// Mini Apps do.
func (a *App) siteBrowser() bool {
	return a.mini != nil && miniapps.SitesAvailable()
}

// trustSite opens link in the browser the Mini Apps run in, and trusts its
// site from then on: the site's links open there without the dialog asking.
// It reports false when there is no browser to open it in.
func (a *App) trustSite(link string) bool {
	if !a.siteBrowser() {
		return false
	}
	host, ok := miniapps.SiteHost(link)
	if !ok {
		return false
	}
	if err := a.preferences.AddTrustedSite(host); err != nil {
		log.Printf("save settings: %v", err)
	}
	w := a.mini
	account := ""
	if w.account != nil {
		account = w.account()
	}
	w.runner.OpenSite(link, account)
	return true
}

// updateMiniApps shows on page what the running Mini Apps asked of the window:
// a link to open, a login to confirm, or why one did not open.
func (a *App) updateMiniApps(gtx layout.Context, p *chatPage, l localization.Catalog) {
	w := a.mini
	if w == nil || p == nil {
		return
	}
	a.takeMiniApps()
	a.returnToApp()
	a.fillScreen()
	w.mu.Lock()
	inline, asks := w.inline, w.asks
	w.inline, w.asks = nil, nil
	links, failure, auths, logins := w.links, w.failure, w.auths, w.logins
	connects, connected := w.connects, w.connected
	w.links, w.failure, w.auths, w.logins = nil, nil, nil, nil
	w.connects, w.connected = nil, nil
	w.mu.Unlock()
	if inline != nil {
		// It is asked of the user in the main window.
		front := w.putAway()
		a.handleInlineApp(gtx, *inline)
		if inline.Result != nil && a.inline.dialog != nil {
			w.again = front
		}
	}
	if failure != nil {
		a.appToast(p, webAppErrorText(failure, l))
	}
	for _, q := range asks {
		a.askForApp(gtx, q)
	}
	for _, ask := range auths {
		a.openAuthorize(gtx, ask)
	}
	for _, ask := range connects {
		a.openWalletConnect(gtx, ask)
	}
	// A login or a connect the window asked of the user is over — the
	// page that asked is gone, or the store answered with what it is —
	// and its window is not left asking of a page that no longer exists.
	// One the user answered closes itself; this closes the rest.
	if len(connected) > 0 || len(logins) > 0 {
		w.mu.Lock()
		authWin, connectWin := w.authWin, w.connectWin
		w.mu.Unlock()
		if authWin != nil {
			authWin.PerformLater(system.ActionClose)
		}
		if connectWin != nil {
			connectWin.PerformLater(system.ActionClose)
		}
	}
	for _, done := range connected {
		a.appToast(p, walletConnectText(done, l))
	}
	for _, done := range logins {
		a.appToast(p, loginText(done, l))
	}
	for _, link := range links {
		a.openAppLink(p, link)
	}
}

// appToast tells how something an app asked for ended: under its page, which
// covers the main window, or in the main window.
func (a *App) appToast(p *chatPage, text string) {
	if x := a.mini.front(); x != nil {
		x.tell(text)
		return
	}
	p.toast.Show(text)
}

// openAppLink opens a link an app asked for. One of Telegram's leads
// somewhere in the main window, and the app is put away for it; for another,
// or one that leads nowhere here, the user is asked under the app's page.
func (a *App) openAppLink(p *chatPage, link string) {
	w := a.mini
	front := w.front()
	if front == nil {
		p.askLink(link)
		return
	}
	if to, ok := model.ParseTelegramLink(link); ok && p.openTelegramLink(to) {
		w.putAway()
		return
	}
	if target, ok := safeURL(link); ok && (p.openSite == nil || !p.openSite(target)) {
		p.linkSite.SetValues(nil)
		front.ask(target, p.openLinkTarget)
	}
}

// returnToApp shows the app again whose message the main window asked about.
func (a *App) returnToApp() {
	w := a.mini
	if w.again == nil {
		return
	}
	if !w.again.w.Away() {
		w.again = nil
	} else if a.inline.dialog == nil {
		w.again.w.Perform(system.ActionRaise)
		w.again = nil
	}
}

// walletConnectText tells how a wallet connect the user was asked about
// ended: the dApp is connected, or why it is not.
func walletConnectText(done walletConnectDone, l localization.Catalog) string {
	if done.err != nil {
		text := l.Format("wallet.connect_failed", map[string]string{"dapp": done.dapp})
		if done.dapp == "" {
			text = webAppErrorText(done.err, l)
		} else {
			text += ": " + mediaErrorText(done.err)
		}
		return text
	}
	return l.Format("wallet.connect_success", map[string]string{"dapp": done.dapp})
}

// loginText tells how a login the user was asked about ended.
func loginText(done loginDone, l localization.Catalog) string {
	if done.err != nil {
		if done.site != "" {
			return l.Format("urlauth.failed", map[string]string{"domain": done.site}) + ": " + mediaErrorText(done.err)
		}
		return mediaErrorText(done.err)
	}
	return l.Format("urlauth.success", map[string]string{"domain": done.site})
}

// closeMiniApps closes what is running, when the window goes.
func (a *App) closeMiniApps() {
	if a.mini == nil {
		return
	}
	// A login's window is the account's own too, and is not to be left
	// asking of a window that is gone; so is a connect's.
	a.mini.mu.Lock()
	authWin := a.mini.authWin
	connectWin := a.mini.connectWin
	a.mini.mu.Unlock()
	if authWin != nil {
		authWin.PerformLater(system.ActionClose)
	}
	if connectWin != nil {
		connectWin.PerformLater(system.ActionClose)
	}
	a.mini.runner.Close()
}

// webAppErrorText says why a Mini App did not open.
func webAppErrorText(err error, l localization.Catalog) string {
	return settingrules.ProgramErrorText(err, "", l)
}

// webAppTheme is the colors of the window, as Mini Apps are told them
// (themeParams of the Bot API).
func webAppTheme(gtx layout.Context) string {
	sc := scheme(gtx)
	hex := func(c token.MatColor) string {
		n := c.AsNRGBA()
		return fmt.Sprintf("#%02x%02x%02x", n.R, n.G, n.B)
	}
	theme := map[string]string{
		"bg_color":                  hex(sc.Surface.Color),
		"text_color":                hex(sc.Surface.OnColor),
		"hint_color":                hex(sc.SurfaceVariant.OnColor),
		"link_color":                hex(sc.Primary.Color),
		"button_color":              hex(sc.Primary.Color),
		"button_text_color":         hex(sc.Primary.OnColor),
		"secondary_bg_color":        hex(sc.SurfaceContainerLow),
		"header_bg_color":           hex(sc.Surface.Color),
		"accent_text_color":         hex(sc.Primary.Color),
		"section_bg_color":          hex(sc.Surface.Color),
		"section_header_text_color": hex(sc.Primary.Color),
		"subtitle_text_color":       hex(sc.SurfaceVariant.OnColor),
		"destructive_text_color":    "#e53935",
	}
	b, _ := json.Marshal(theme)
	return string(b)
}

// botOf is the bot a message of the chat is from, for the Mini App its
// buttons open: the message's sender, or the bot the chat is with.
func (p *chatPage) botOf(chat int64, m model.Message) int64 {
	if m.SenderID != 0 && !m.Outgoing {
		return m.SenderID
	}
	if p.kind == model.KindBot {
		return chat
	}
	return 0
}

// pressWebView opens the Mini App of a WebView button b of message m.
func (p *chatPage) pressWebView(gtx layout.Context, chat int64, m model.Message, b model.MessageButton) {
	if p.openWebApp == nil {
		return
	}
	bot := p.botOf(chat, m)
	if bot == 0 {
		return
	}
	kind := model.WebViewInline
	if b.Kind == "simple_webview" {
		kind = model.WebViewSimple
	}
	p.openWebApp(gtx, p, model.WebViewRequest{Kind: kind, Chat: chat, Bot: bot, URL: b.URL}, b.Text)
}
