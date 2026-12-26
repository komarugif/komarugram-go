// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/miniapp"
)

// walletConnectEnd is how a connect the user was asked about ended:
// the dApp, and the error of one that did not.
type walletConnectEnd struct {
	dapp string
	err  error
}

type fakeStore struct {
	mu       sync.Mutex
	requests []model.WebViewRequest
	sent     []string
	prolongs int
	err      error
	// What the store answers a login with, and what it was asked:
	// the URL and origin of messages.requestUrlAuth, and what was
	// accepted or declined.
	authMu       sync.Mutex
	authAsked    [][2]string
	authAccepts  []authCall
	authDecline  []string
	authAnswer   model.URLAuth
	acceptAnswer model.URLAuth
	authErr      error
	// What the store answers a connect with, and what it was asked: the
	// link of the session, and the password the answer carried.
	connectMu         sync.Mutex
	connectAsked      []model.WalletConnectLink
	connectDeclined   []string
	connectAnswers    []string
	connectPrompt     model.WalletConnectPrompt
	connectErr        error
	connectDeclineErr error
}

type authCall struct {
	url          string
	write, phone bool
	code         string
}

func (s *fakeStore) RequestWebView(_ context.Context, req model.WebViewRequest) (model.WebView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, req)
	if s.err != nil {
		return model.WebView{}, s.err
	}
	return model.WebView{URL: "https://app.example/x?a=1#tgWebAppData=query_id%3D1&tgWebAppStartParam=go", QueryID: 77}, nil
}
func (s *fakeStore) ProlongWebView(context.Context, model.WebViewRequest, int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prolongs++
	return nil
}
func (s *fakeStore) SendWebViewData(_ context.Context, bot int64, button, data string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, strings.Join([]string{itoa(bot), button, data}, "|"))
	return nil
}

// The store answers logins as Telegram would, recording what it was asked.
func (s *fakeStore) RequestURLAuth(_ context.Context, url, origin string) (model.URLAuth, error) {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	s.authAsked = append(s.authAsked, [2]string{url, origin})
	return s.authAnswer, s.authErr
}

func (s *fakeStore) AcceptURLAuth(_ context.Context, url string, write, phone bool, code string) (model.URLAuth, error) {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	s.authAccepts = append(s.authAccepts, authCall{url, write, phone, code})
	return s.acceptAnswer, s.authErr
}

// WalletConnectSession implements model.WalletConnectStore.
func (s *fakeStore) WalletConnectSession(ctx context.Context, link model.WalletConnectLink) (model.WalletConnectPrompt, error) {
	select {
	case <-ctx.Done():
		return model.WalletConnectPrompt{}, ctx.Err()
	case <-time.After(50 * time.Millisecond):
	}
	s.connectMu.Lock()
	s.connectAsked = append(s.connectAsked, link)
	prompt, err := s.connectPrompt, s.connectErr
	s.connectMu.Unlock()
	if err == nil {
		// The connect asks for a proof when its link carried one, as the
		// store's own answer does.
		prompt.Proof = link.ProofPayload != ""
		prompt.State = link
	}
	return prompt, err
}

// WalletConnectDecline implements model.WalletConnectStore.
func (s *fakeStore) WalletConnectDecline(_ context.Context, prompt model.WalletConnectPrompt) error {
	s.connectMu.Lock()
	defer s.connectMu.Unlock()
	s.connectDeclined = append(s.connectDeclined, prompt.Dapp)
	return s.connectDeclineErr
}

// WalletConnectAnswer implements model.WalletConnectStore.
func (s *fakeStore) WalletConnectAnswer(ctx context.Context, prompt model.WalletConnectPrompt, password []byte, keepKey bool) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(50 * time.Millisecond):
	}
	s.connectMu.Lock()
	defer s.connectMu.Unlock()
	s.connectAnswers = append(s.connectAnswers, string(password))
	return nil
}

func (s *fakeStore) DeclineURLAuth(_ context.Context, url string) error {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	s.authDecline = append(s.authDecline, url)
	return nil
}

// fakeApp is an app whose page a test speaks for.
type fakeApp struct {
	mu     sync.Mutex
	events []miniapp.Event
	sends  []string
	// sentTo are the events sent to one frame, as frame, origin, event
	// and data; navs are the navigations the page reports, and movedTo
	// the ones the client opened it on. homepage is the page's origin.
	sentTo   []string
	navs     []string
	asks     []string
	movedTo  []string
	homepage string
	evals    []string
	closed   bool
}

func (a *fakeApp) Events() []miniapp.Event {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]miniapp.Event(nil), a.events...)
}
func (a *fakeApp) Send(_ context.Context, t, data string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sends = append(a.sends, t+" "+data)
	return nil
}
func (a *fakeApp) Eval(_ context.Context, expr string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.evals = append(a.evals, expr)
	return "", nil
}
func (a *fakeApp) SendTo(_ context.Context, frame, origin, t, data string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sentTo = append(a.sentTo, frame+"|"+origin+"|"+t+"|"+data)
	return nil
}
func (a *fakeApp) PageOrigin() string { return a.homepage }
func (a *fakeApp) Navigations() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.navs...)
}
func (a *fakeApp) WindowAsks() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.asks...)
}

// ask notes that the page asked to have url opened in a new window.
func (a *fakeApp) ask(url string) {
	a.mu.Lock()
	a.asks = append(a.asks, url)
	a.mu.Unlock()
}
func (a *fakeApp) Navigate(_ context.Context, url string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.movedTo = append(a.movedTo, url)
	return nil
}
func (a *fakeApp) Running() bool { a.mu.Lock(); defer a.mu.Unlock(); return !a.closed }
func (a *fakeApp) Err() error    { return nil }
func (a *fakeApp) Close()        { a.mu.Lock(); a.closed = true; a.mu.Unlock() }
func (a *fakeApp) emit(t, data string) {
	a.mu.Lock()
	a.events = append(a.events, miniapp.Event{Type: t, Data: data, At: time.Now()})
	a.mu.Unlock()
}

// emitFrom is emit, from a frame the browser would name: frame, at origin.
func (a *fakeApp) emitFrom(frame, origin, t, data string) {
	a.mu.Lock()
	a.events = append(a.events, miniapp.Event{Type: t, Data: data, Frame: frame, Origin: origin, At: time.Now()})
	a.mu.Unlock()
}

// moved tells the page's main frame was opened on url.
func (a *fakeApp) moved(url string) {
	a.mu.Lock()
	a.navs = append(a.navs, url)
	a.mu.Unlock()
}
func (a *fakeApp) got() (sends, evals []string, closed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.sends...), append([]string(nil), a.evals...), a.closed
}

type harness struct {
	t        *testing.T
	store    *fakeStore
	app      *fakeApp
	r        *Runner
	mu       sync.Mutex
	links    []string
	failed   []error
	url      string
	params   miniapp.Params
	prof     miniapp.Profile
	site     *fakeApp
	siteURL  string
	siteProf miniapp.Profile
	// theme is the window's, some color unless it is set.
	theme string
	// auths are the logins the user was asked to confirm, answered by
	// reply; logins are how they ended, site and error.
	auths  []AuthorizeRequest
	reply  func(AuthorizeRequest, func(Answer)) // nil answers as the user would not
	logins []loginDone
	// connects are the dApp connects the user was asked to confirm,
	// answered by connectReply; connected is how they ended.
	connects        []WalletConnect
	connectReply    func(WalletConnect, func(WalletConnectAnswer)) // nil answers as the user would not
	walletConnected []walletConnectEnd
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, store: &fakeStore{}, app: &fakeApp{}, site: &fakeApp{}}
	h.r = New(h.store, Hooks{
		Link:   func(u string) { h.mu.Lock(); h.links = append(h.links, u); h.mu.Unlock() },
		Failed: func(err error) { h.mu.Lock(); h.failed = append(h.failed, err); h.mu.Unlock() },
		Authorize: func(req AuthorizeRequest, answer func(Answer)) {
			h.mu.Lock()
			h.auths = append(h.auths, req)
			reply := h.reply
			h.mu.Unlock()
			if reply != nil {
				reply(req, answer)
			}
		},
		Login: func(site string, err error) {
			h.mu.Lock()
			h.logins = append(h.logins, loginDone{site: site, err: err})
			h.mu.Unlock()
		},
		ConnectWallet: func(ask WalletConnect, answer func(WalletConnectAnswer)) {
			h.mu.Lock()
			h.connects = append(h.connects, ask)
			reply := h.connectReply
			h.mu.Unlock()
			if reply != nil {
				reply(ask, answer)
			}
		},
		Connected: func(dapp string, err error) {
			h.mu.Lock()
			h.walletConnected = append(h.walletConnected, walletConnectEnd{dapp: dapp, err: err})
			h.mu.Unlock()
		},
	}, func() miniapp.Storage { return miniapp.PerApp }, "/profiles")
	h.r.open = func(_ context.Context, u string, p miniapp.Params, prof miniapp.Profile, _ Launch) (App, error) {
		h.mu.Lock()
		h.url, h.params, h.prof = u, p, prof
		h.mu.Unlock()
		return h.app, nil
	}
	h.r.openSite = func(_ context.Context, u string, prof miniapp.Profile) (App, error) {
		h.mu.Lock()
		h.siteURL, h.siteProf = u, prof
		h.mu.Unlock()
		return h.site, nil
	}
	// New leaves these out in a browser, where the harness's windows are not.
	h.r.auth, h.r.connect = h.store, h.store
	t.Cleanup(h.r.Close)
	return h
}

func (h *harness) launch(kind model.WebViewKind) {
	h.r.Open(Launch{Request: model.WebViewRequest{Kind: kind, Chat: 9, Bot: 55, URL: "https://app.example/x"}, Button: "Open", Account: "acc"}, cmp.Or(h.theme, `{"bg_color":"#fff"}`))
}

func (h *harness) wait(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out: %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// The link Telegram answers with is opened with its fragment kept, and what
// it left out added.
func TestLaunchParams(t *testing.T) {
	base, p := LaunchParams("https://app.example/x?a=1#tgWebAppData=query_id%3D1&tgWebAppStartParam=go&tgWebAppVersion=8.0", `{"a":1}`)
	if base != "https://app.example/x?a=1" {
		t.Fatalf("base %q", base)
	}
	if p.InitData != "query_id%3D1" || p.Version != "8.0" || p.Platform != platform || p.ThemeParams != "%7B%22a%22%3A1%7D" || p.Extra != "tgWebAppStartParam=go" {
		t.Fatalf("params %+v", p)
	}
	base, p = LaunchParams("https://app.example/", "")
	if base != "https://app.example/" || p.Version != "8.0" || p.InitData != "" || p.Extra != "" {
		t.Fatalf("without a fragment: %q %+v", base, p)
	}
}

// The runner asks Telegram, opens the page under the bot's own profile, and
// answers what the page asks.
func TestRunnerServesTheApp(t *testing.T) {
	h := newHarness(t)
	h.launch(model.WebViewInline)
	h.wait("the app to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.url != "" })
	h.mu.Lock()
	if h.url != "https://app.example/x?a=1" || h.params.InitData != "query_id%3D1" || h.params.Extra != "tgWebAppStartParam=go" {
		t.Errorf("opened %q %+v", h.url, h.params)
	}
	if h.prof.Storage != miniapp.PerApp || h.prof.App != "55" || h.prof.Account != "acc" || h.prof.Root != "/profiles" {
		t.Errorf("profile %+v", h.prof)
	}
	h.mu.Unlock()
	if req := h.store.requests[0]; req.Kind != model.WebViewInline || req.Chat != 9 || req.Bot != 55 || req.Theme != `{"bg_color":"#fff"}` {
		t.Errorf("asked %+v", req)
	}

	h.app.emit("web_app_request_theme", "")
	h.app.emit("web_app_open_link", `{"url":"https://example.org/page"}`)
	h.app.emit("web_app_open_tg_link", `{"path_full":"/somebot?start=1"}`)
	h.app.emit("web_app_invoke_custom_method", `{"req_id":"r1","method":"getStorageValues","params":{}}`)
	h.wait("the answers", func() bool { s, _, _ := h.app.got(); return len(s) >= 2 })
	h.wait("the links", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.links) == 2 })
	sends, _, closed := h.app.got()
	if closed {
		t.Fatal("the app was closed")
	}
	want := []string{`theme_changed {"theme_params":{"bg_color":"#fff"}}`, `custom_method_invoked {"error":"METHOD_INVALID","req_id":"r1"}`}
	for i, w := range want {
		if sends[i] != w {
			t.Errorf("sent %q, want %q", sends[i], w)
		}
	}
	if h.links[0] != "https://example.org/page" || h.links[1] != "https://t.me/somebot?start=1" {
		t.Errorf("links %v", h.links)
	}
}

// What a keyboard button's app hands over goes to its bot, and closes it.
func TestRunnerSendsData(t *testing.T) {
	h := newHarness(t)
	h.launch(model.WebViewSimple)
	h.wait("the app to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.url != "" })
	h.app.emit("web_app_data_send", `{"data":"hello"}`)
	h.wait("the app to close", func() bool { _, _, c := h.app.got(); return c })
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	if len(h.store.sent) != 1 || h.store.sent[0] != "55|Open|hello" {
		t.Fatalf("sent %v", h.store.sent)
	}
}

// The app closes itself.
func TestRunnerCloses(t *testing.T) {
	h := newHarness(t)
	h.launch(model.WebViewMenu)
	h.wait("the app to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.url != "" })
	h.app.emit("web_app_close", "")
	h.wait("the app to close", func() bool { _, _, c := h.app.got(); return c })
}

// The main and back buttons are drawn in the page, the main one with the
// state the app set; hiding it takes it away.
func TestRunnerDrawsButtons(t *testing.T) {
	h := newHarness(t)
	h.launch(model.WebViewInline)
	h.wait("the app to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.url != "" })
	h.app.emit("web_app_setup_main_button", `{"is_visible":true,"is_active":true,"text":"Pay 5","color":"#123456","text_color":"#ffffff"}`)
	h.app.emit("web_app_setup_back_button", `{"is_visible":true}`)
	h.wait("both buttons", func() bool { _, e, _ := h.app.got(); return len(e) == 2 })
	_, evals, _ := h.app.got()
	if !strings.Contains(evals[0], `"text":"Pay 5"`) || !strings.Contains(evals[0], "_button_pressed") {
		t.Errorf("main button script %q", evals[0])
	}
	if !strings.Contains(evals[1], "back_button_pressed") || !strings.HasSuffix(evals[1], "(true)") {
		t.Errorf("back button script %q", evals[1])
	}
	// The same state again draws nothing new.
	h.app.emit("web_app_setup_main_button", `{"is_visible":true,"is_active":true,"text":"Pay 5","color":"#123456","text_color":"#ffffff"}`)
	h.app.emit("web_app_setup_main_button", `{"is_visible":false}`)
	h.wait("the button to go", func() bool { _, e, _ := h.app.got(); return len(e) == 3 })
	_, evals, _ = h.app.got()
	if !strings.Contains(evals[2], `{"main":{"is_visible":false`) {
		t.Errorf("hiding script %q", evals[2])
	}
}

// A refused request is told, and no browser opens.
func TestRunnerFailure(t *testing.T) {
	h := newHarness(t)
	h.store.err = errors.New("BOT_INVALID")
	h.launch(model.WebViewInline)
	h.wait("the failure", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.failed) == 1 })
	if h.url != "" {
		t.Fatal("a browser opened for a refused request")
	}
}

// A trusted site is one exact https host of the list, however its link is
// spelled; lookalikes and plain http are not. The host is told either way.
func TestTrustedSite(t *testing.T) {
	trusted := []string{"fragment.com", "Example.ORG"}
	for _, test := range []struct {
		link   string
		host   string
		isTrue bool
	}{
		{"https://fragment.com", "fragment.com", true},
		{"https://fragment.com/username/some", "fragment.com", true},
		{"https://FRAGMENT.com/username/some?a=b", "fragment.com", true},
		{"https://example.org", "example.org", true},
		{"https://EXAMPLE.org/deep/path", "example.org", true},
		{"https://fragment.com.evil.example", "fragment.com.evil.example", false},
		{"https://evil.example/fragment.com", "evil.example", false},
		{"https://sub.fragment.com", "sub.fragment.com", false},
		{"http://fragment.com", "", false},
		{"https://example.net", "example.net", false},
		{"fragment.com", "", false},
		{"", "", false},
	} {
		if TrustedSite(test.link, trusted) != test.isTrue {
			t.Errorf("%s trusted: %v", test.link, TrustedSite(test.link, trusted))
		}
		if host, ok := TrustedHost(test.link, trusted); host != test.host || ok != test.isTrue {
			t.Errorf("%s has host %q, %v", test.link, host, ok)
		}
	}
}

// A page of a trusted site opens in the browser the Mini Apps run in, under
// the site's own profile, and stays until it or the runner closes.
func TestRunnerOpensTrustedSite(t *testing.T) {
	h := newHarness(t)
	h.r.OpenSite("https://fragment.com/username/some", "acc")
	h.wait("the site to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.siteURL != "" })
	h.mu.Lock()
	if h.siteURL != "https://fragment.com/username/some" {
		t.Errorf("opened %q", h.siteURL)
	}
	if h.siteProf.Storage != miniapp.PerApp || h.siteProf.App != "fragment.com" || h.siteProf.Account != "acc" || h.siteProf.Root != "/profiles" {
		t.Errorf("profile %+v", h.siteProf)
	}
	h.mu.Unlock()
	if _, _, closed := h.site.got(); closed {
		t.Fatal("the site was closed")
	}
	h.r.Close()
	h.wait("the site to close", func() bool { _, _, c := h.site.got(); return c })
}

func TestInlineAppRequests(t *testing.T) {
	h := newHarness(t)
	asks := make(chan InlineRequest, 4)
	h.r.hooks.Inline = func(r InlineRequest) { asks <- r }
	h.launch(model.WebViewSwitch)
	h.app.emitFrom("foreign", "https://other.invalid", "web_app_send_prepared_message", `{"id":"other"}`)
	for i, code := range []string{"USER_DECLINED", ""} {
		h.app.emit("web_app_send_prepared_message", `{"id":"forecast"}`)
		h.wait("preview", func() bool { return len(asks) > 0 })
		r := <-asks
		if r.Launch.Bot != 55 || r.Launch.Chat != 9 || r.MessageID != "forecast" || r.Result == nil {
			t.Fatalf("request %+v", r)
		}
		r.Result <- code
		h.wait("response", func() bool { s, _, _ := h.app.got(); return len(s) > i })
	}
	s, _, closed := h.app.got()
	if closed || s[0] != `prepared_message_failed {"error":"USER_DECLINED"}` || s[1] != "prepared_message_sent {}" {
		t.Fatalf("replies %v, closed %v", s, closed)
	}
	h.app.emit("web_app_switch_inline_query", `{"query":"ignored","chat_types":["invalid"]}`)
	h.app.emit("web_app_switch_inline_query", `{"query":"London","chat_types":["groups","users"]}`)
	h.wait("switch", func() bool { _, _, closed := h.app.got(); return closed && len(asks) > 0 })
	if r := <-asks; r.Switch.Query != "London" || r.Switch.SamePeer || r.Switch.Peers != model.InlineChat|model.InlineMegagroup|model.InlinePM {
		t.Fatalf("switch %+v", r)
	}
}
