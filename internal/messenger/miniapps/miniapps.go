// SPDX-License-Identifier: Unlicense OR MIT

// Package miniapps runs the Mini Apps of Telegram bots for the messenger: it
// asks Telegram for the link (messages.requestWebView), opens it in the user's
// Chromium with pkg/miniapp, and does what the app asks of its client. Pages
// of sites the client trusts with that browser — a setting says which,
// fragment.com trusted out of the box — it opens the same way, without the
// Telegram transport.
//
// Official clients draw the app's header and its main and back buttons around
// a webview. The app here lives in a window of the browser, which cannot be
// drawn around, so those two buttons are drawn inside the page. In a browser
// the client is a page itself: an app is in a frame of it, in a window of the
// page's (page_js.go), and sites and logins are the browser's own. On Android
// the page lies in the client's own window, which draws around it (Shown).
package miniapps

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/miniapp"
)

const (
	// version and platform (page_other.go) are what Mini Apps are told,
	// unless Telegram's link says otherwise. Apps know Telegram's own
	// platform names.
	version = "8.0"
	// poll is how often the events of a running app are looked at, and
	// prolongEvery how often Telegram is told an inline app is still open
	// (it asks for at least once a minute).
	poll         = 100 * time.Millisecond
	prolongEvery = 45 * time.Second
	// requestTimeout is how long Telegram has to hand out the link.
	requestTimeout = time.Minute
)

// App is a running Mini App: a *miniapp.Bridge, or what a test gives instead.
type App interface {
	Events() []miniapp.Event
	Send(ctx context.Context, eventType, data string) error
	// SendTo delivers an event to the frame an Event's Frame names, which
	// must still be at the origin the Event reported.
	SendTo(ctx context.Context, frame, origin, eventType, data string) error
	// PageOrigin is the origin of the page's main frame.
	PageOrigin() string
	// Navigations are the URLs the page's main frame has been opened on,
	// newest last.
	Navigations() []string
	// WindowAsks are the URLs the page asked to have opened in a new
	// window, newest last: a link the client decides about, not the page.
	WindowAsks() []string
	// Navigate opens the page's main frame on url, in the same window.
	Navigate(ctx context.Context, url string) error
	Eval(ctx context.Context, expression string) (string, error)
	Running() bool
	Err() error
	Close()
}

// Hooks are what the runner asks of the messenger's UI. They are called from
// the runner's goroutines.
type Hooks struct {
	// Inline routes the two inline SDK requests to the account window.
	Inline func(InlineRequest)

	// Show has the window show an app whose page lies in it, and returns what
	// is called when anything of it changes, which does not wait.
	Show func(*Shown) (changed func())
	// Ask asks the user what the app asks of them: q.Reply answers it.
	Ask func(q *Question)
	// Link asks to open a link the app wants opened.
	Link func(url string)
	// Failed tells that an app did not open or stopped, with why.
	Failed func(err error)
	// Authorize asks the user to confirm a login to a site or an app that
	// the page asked for, with what Telegram reported of it; answer is
	// called once with the user's decision.
	Authorize func(req AuthorizeRequest, answer func(Answer))
	// Login tells how a login the user was asked about ended: the site is
	// logged in, or err says why it is not.
	Login func(site string, err error)
	// ConnectWallet asks the user to connect the wallet to a dApp the
	// page asked for, with what the server learned of it; answer is called
	// once with the user's decision, its password empty on refusal.
	ConnectWallet func(ask WalletConnect, answer func(WalletConnectAnswer))
	// Connected tells how a wallet connect the user was asked about ended:
	// the dApp is connected, or err says why it is not.
	Connected func(dapp string, err error)
}

// WalletConnect is a dApp the page asks to connect the wallet to, with
// what the user is asked to confirm.
type WalletConnect struct {
	model.WalletConnectPrompt
	// Ret is where to return the page when the connect is done; empty
	// leaves the page where it is.
	Ret string
}

// WalletConnectAnswer is the user's decision about a WalletConnect.
type WalletConnectAnswer struct {
	Allow bool
	// Password unlocks the wallet's phrase; empty refuses the connect.
	Password []byte
	// KeepKey stores the session key in the account's encrypted database:
	// the dApp's requests are then opened without a password.
	KeepKey bool
}

// AuthorizeRequest is a login to a site or an app that the user is asked to
// confirm: what the page asked for, and what Telegram reported of it.
type AuthorizeRequest struct {
	model.URLAuthRequest
	// URL is the tg://oauth link the login is by, to decline by.
	URL string
	// Origin is the page that asked for the login; empty when a link the
	// user followed did.
	Origin string
}

// Answer is the user's decision about an AuthorizeRequest.
type Answer struct {
	Allow bool
	// Write lets the bot message the user, Phone shares the user's phone
	// number with the site.
	Write, Phone bool
	// MatchCode is the code the user picked off the site's login page.
	MatchCode string
}

// Launch is one app to open.
type Launch struct {
	Request model.WebViewRequest
	// Button is the text of the keyboard button it came from, which
	// sendData names.
	Button string
	// Account identifies whose apps share a profile.
	Account string
	// Title is of the app's window, where that is the client's to name, as
	// in a browser. Silent is shown there when the app's page says nothing,
	// with NewTab on the button that opens it in a tab of its own.
	Title, Silent, NewTab string
	// Words are on the buttons of the app's popups.
	Words Words
}

// Runner opens Mini Apps and keeps the ones running.
type Runner struct {
	store model.WebViewStore
	// auth logs the user into sites the pages ask, when the store can;
	// connect connects the wallet to dApps the pages ask, when it can.
	auth    model.URLAuthStore
	connect model.WalletConnectStore
	// methods does what apps ask of Telegram, when the store can.
	methods model.WebAppStore
	hooks   Hooks
	storage func() miniapp.Storage
	root    string
	// open starts the app of a launch: miniapp.Open, or a window of the page
	// (openInPage). Tests replace it.
	open func(ctx context.Context, url string, params miniapp.Params, profile miniapp.Profile, l Launch) (App, error)
	// openSite starts a page of a trusted site; miniapp.OpenSite, which
	// tests replace.
	openSite func(ctx context.Context, url string, profile miniapp.Profile) (App, error)
	// view is the page of an app in the client's window; pageView, which
	// tests replace.
	view func(app App, changed func()) PageView

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	running map[*run]bool
}

// New returns a runner for store. storage says what apps may keep, and root
// is where kept profiles live.
func New(store model.WebViewStore, hooks Hooks, storage func() miniapp.Storage, root string) *Runner {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Runner{
		store: store, hooks: hooks, storage: storage, root: root,
		open: func(ctx context.Context, url string, params miniapp.Params, profile miniapp.Profile, l Launch) (App, error) {
			if inPage {
				return openInPage(url, params, l)
			}
			return miniapp.Open(ctx, url, params, profile)
		},
		openSite: func(ctx context.Context, url string, profile miniapp.Profile) (App, error) {
			return miniapp.OpenSite(ctx, url, profile, miniapp.Page{Width: 420, Height: 720})
		},
		view: pageView,
		ctx:  ctx, cancel: cancel, running: map[*run]bool{},
	}
	if methods, ok := store.(model.WebAppStore); ok {
		r.methods = methods
	}
	if inPage {
		// A page of another site cannot be told from the one that took its
		// place, so none is logged in or given the wallet.
		return r
	}
	if auth, ok := store.(model.URLAuthStore); ok {
		r.auth = auth
	}
	if connect, ok := store.(model.WalletConnectStore); ok {
		r.connect = connect
	}
	return r
}

// Available reports whether there is something to run apps in.
func Available() bool { return inPage || miniapp.Available() }

// SitesAvailable reports whether there is a browser to open sites in.
func SitesAvailable() bool { return miniapp.Available() }

// Close closes every running app and stops the runner.
func (r *Runner) Close() {
	r.cancel()
	r.mu.Lock()
	var apps []*run
	for a := range r.running {
		apps = append(apps, a)
	}
	r.mu.Unlock()
	for _, a := range apps {
		a.app.Close()
	}
	r.wg.Wait()
}

// Open asks Telegram for the app and opens it, in the background.
func (r *Runner) Open(l Launch, theme string) {
	l.Request.Theme = theme
	r.wg.Add(1)
	go func() {
		defer crash.Recover("mini app", func(e *crash.Panic) {
			if r.ctx.Err() == nil && r.hooks.Failed != nil {
				r.hooks.Failed(e)
			}
		})
		defer r.wg.Done()
		if err := r.launch(l); err != nil && r.ctx.Err() == nil && r.hooks.Failed != nil {
			r.hooks.Failed(err)
		}
	}()
}

// OpenSite opens link, a page of a trusted site, in the browser the Mini
// Apps run in: without the Telegram transport, for the page belongs to the
// site, not to a bot. account names whose profiles the pages share, as for
// a Mini App.
func (r *Runner) OpenSite(link, account string) {
	r.wg.Add(1)
	go func() {
		defer crash.Recover("trusted site", func(e *crash.Panic) {
			if r.ctx.Err() == nil && r.hooks.Failed != nil {
				r.hooks.Failed(e)
			}
		})
		defer r.wg.Done()
		if err := r.launchSite(link, account); err != nil && r.ctx.Err() == nil && r.hooks.Failed != nil {
			r.hooks.Failed(err)
		}
	}()
}

func (r *Runner) launch(l Launch) error {
	ctx, cancel := context.WithTimeout(r.ctx, requestTimeout)
	view, err := r.store.RequestWebView(ctx, l.Request)
	cancel()
	if err != nil {
		return err
	}
	base, params := LaunchParams(view.URL, l.Request.Theme)
	if view.BotInline && !strings.Contains(params.Extra, "tgWebAppBotInline=") {
		params.Extra = strings.TrimPrefix(params.Extra+"&tgWebAppBotInline=1", "&")
	}
	profile := miniapp.Profile{Storage: r.storage(), Root: r.root, Account: l.Account}
	if l.Request.Bot != 0 {
		profile.App = itoa(l.Request.Bot)
	} else {
		profile.App = l.Request.BotUsername
	}
	if view.Bot != 0 {
		l.Request.Bot = view.Bot
	}
	app, err := r.open(r.ctx, base, params, profile, l)
	if err != nil {
		return err
	}
	runCtx, runCancel := context.WithCancel(r.ctx)
	run := &run{r: r, ctx: runCtx, cancel: runCancel, app: app, launch: l, queryID: view.QueryID, theme: l.Request.Theme,
		methods: make(chan struct{}, methodsAtOnce)}
	run.show(l.Title)
	r.track(app, run)
	return nil
}

func (r *Runner) launchSite(link, account string) error {
	host, ok := SiteHost(link)
	if !ok {
		return nil
	}
	// What a site keeps it finds again, and no other site — nor the same
	// site under another account — can reach it, as with a Mini App.
	profile := miniapp.Profile{Storage: miniapp.PerApp, Root: r.root, Account: account, App: host}
	app, err := r.openSite(r.ctx, link, profile)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(r.ctx)
	run := &run{r: r, ctx: ctx, cancel: cancel, app: app}
	run.show(host)
	r.track(app, run)
	return nil
}

// track keeps run until its window closes, closing it after.
func (r *Runner) track(app App, run *run) {
	r.mu.Lock()
	r.running[run] = true
	r.mu.Unlock()
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		func() {
			// The app is closed after a panic too.
			defer crash.Recover("mini app", nil)
			run.loop()
		}()
		// The window is gone: what it asked of the user is not to be
		// asked of a page that no longer exists.
		run.cancel()
		r.mu.Lock()
		delete(r.running, run)
		r.mu.Unlock()
		app.Close()
	}()
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// SiteHost tells the host of link if it is an https page with a host: what
// the browser of the Mini Apps could open.
func SiteHost(link string) (host string, ok bool) {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" {
		return "", false
	}
	return strings.ToLower(u.Hostname()), u.Hostname() != ""
}

// TrustedHost tells the host of link if it is one of the trusted sites, the
// hosts the client opens in the browser its Mini Apps run in without
// asking. TrustedSite says whether it is one at all.
func TrustedHost(link string, trusted []string) (host string, ok bool) {
	host, ok = SiteHost(link)
	return host, ok && slices.ContainsFunc(trusted, func(h string) bool { return strings.EqualFold(h, host) })
}

// TrustedSite reports whether link is a page of a trusted site.
func TrustedSite(link string, trusted []string) bool {
	_, ok := TrustedHost(link, trusted)
	return ok
}

// LaunchParams splits the link Telegram answers with into the page to open
// and the launch parameters of its fragment. What Telegram put in the
// fragment stays; what it left out (this client's version, platform and
// colors) is added, and the rest is kept as it came.
func LaunchParams(link, theme string) (string, miniapp.Params) {
	base, fragment, _ := strings.Cut(link, "#")
	p := miniapp.Params{Version: version, Platform: platform, ThemeParams: url.QueryEscape(theme)}
	var extra []string
	for _, field := range strings.Split(fragment, "&") {
		if field == "" {
			continue
		}
		key, value, _ := strings.Cut(field, "=")
		switch key {
		case "tgWebAppData":
			p.InitData = value
		case "tgWebAppVersion":
			p.Version = value
		case "tgWebAppPlatform":
			p.Platform = value
		case "tgWebAppThemeParams":
			p.ThemeParams = value
		default:
			extra = append(extra, field)
		}
	}
	p.Extra = strings.Join(extra, "&")
	return base, p
}
