// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Firefox is driven over WebDriver BiDi, which it serves itself: Mozilla
// removed its partial DevTools protocol in Firefox 141. The two halves of
// the transport are a preload script, which runs before the page's own and
// is handed a channel to send through, and an evaluation; the page is
// opened after the preload script is in place, so nothing reloads.
// Firefox has no --app window: a style sheet in the profile hides its
// toolbars instead.

// channelName is the BiDi channel the shim sends through. Unlike the CDP
// binding it is not a name in the page: the page holds only the function.
const channelName = "telegram-webview-proxy"

// firefoxPrefs are the preferences of a profile Firefox runs a Mini App or
// a page of the client's in, written to user.js, which Firefox reads at
// every start.
var firefoxPrefs = []struct {
	name  string
	value any
}{
	// Firefox under remote control sets preferences meant for tests, and
	// among them turns off Safe Browsing, the popup blocker and tracking
	// protection: none of that is for a stranger's page.
	{"remote.prefs.recommended", false},
	// userChrome.css, which hides the toolbars.
	{"toolkit.legacyUserProfileCustomizations.stylesheets", true},
	// Nothing of a first start: no welcome page, no question about the
	// default browser, no notices about data, the terms of use or what is
	// new.
	{"browser.shell.checkDefaultBrowser", false},
	{"browser.aboutwelcome.enabled", false},
	{"zen.welcome-screen.seen", true},
	{"browser.startup.homepage_override.mstone", "ignore"},
	{"startup.homepage_welcome_url", "about:blank"},
	{"startup.homepage_welcome_url.additional", ""},
	{"datareporting.policy.dataSubmissionPolicyBypassNotification", true},
	{"termsofuse.bypassNotification", true},
	{"toolkit.telemetry.reportingpolicy.firstRun", false},
	// A blank start, never the pages of the last run, and no safe mode
	// offered after a crash: the page is opened over the protocol.
	{"browser.startup.page", 0},
	{"browser.sessionstore.resume_from_crash", false},
	{"browser.startup.couldRestoreSession.count", -1},
	{"toolkit.startup.max_resumed_crashes", -1},
	// No asking before the window closes.
	{"browser.tabs.warnOnClose", false},
	{"browser.warnOnQuit", false},
	// A Mini App is a client surface, not a page the user browsed to: no
	// offer to translate it, as in Chromium.
	{"browser.translations.automaticallyPopup", false},
	// LibreWolf resists fingerprinting: it asks, in a dialog that holds up
	// the page, whether pages are to be asked for in English, and makes the
	// window a size of its own choosing. A Mini App gets the user's Telegram
	// id and name in its launch parameters, so there is nothing to hide from
	// it this way.
	{"privacy.resistFingerprinting", false},
	{"privacy.spoof_english", 1},
	// LibreWolf also clears what pages stored when it quits. What a Mini App
	// keeps is the client's setting (Profile): a throwaway profile is removed
	// whole, a kept one keeps it.
	{"privacy.sanitize.sanitizeOnShutdown", false},
	// The window manager's title bar: one drawn by the browser itself, as
	// Waterfox does by default, goes with the toolbars, and the window could
	// then be neither moved nor closed.
	{"browser.tabs.inTitlebar", 0},
	// A page the Mini App opens gets a window of its own: in a tab it would
	// cover the app, with the tab bar hidden.
	{"browser.link.open_newwindow", 2},
	{"browser.link.open_newwindow.restriction", 0},
}

// firefoxPagePrefs are added for a page of the client's own: the player's
// video plays without a click in it, as the window opens because the user
// asked for the video.
var firefoxPagePrefs = []struct {
	name  string
	value any
}{
	{"media.autoplay.default", 0},
}

// userChrome hides Firefox's toolbars and sidebars, and the lines and
// margins between them and the page (Firefox draws a line under the
// toolbars, LibreWolf one over the page, Waterfox has its own sidebar and
// margins around the page), leaving the page alone in its window, and lets the window be as narrow as a Mini App's: Firefox keeps
// its own about 500 pixels wide for the toolbars.
const userChrome = `/* Written by KomaruGram at every start of a Mini App. */
#TabsToolbar, #nav-bar, #PersonalToolbar, #titlebar, #sidebar-main, #sidebar-box,
#sidebar-container, #sidebar-launcher-splitter, #sidebar-splitter {
  visibility: collapse !important;
}
:root, #main-window, #navigator-toolbox, #browser, #tabbrowser-tabbox {
  min-width: 0 !important;
}
#navigator-toolbox, .browserContainer {
  border: none !important;
}
#navigator-toolbox, #browser {
  margin: 0 !important;
  padding: 0 !important;
}
/* The robot Firefox shows while it is remote-controlled sits in the URL bar,
   which is drawn over the page even with its toolbar hidden. */
#remote-control-box {
  display: none !important;
}
/* Notices of the browser's own, such as LibreWolf's that the default search
   engine changed, go over the app; a page's own notices stay. */
.global-notificationbox {
  display: none !important;
}
`

// seedFirefoxProfile writes what Firefox is to start with into profile, at
// every start: the preferences, the style sheet, and the size of the window,
// which Firefox keeps in xulstore.json. These files are the client's; what
// the Mini App stores lives in others.
func seedFirefoxProfile(profile string, page Page, own bool) error {
	if err := os.MkdirAll(filepath.Join(profile, "chrome"), 0o700); err != nil {
		return err
	}
	var prefs strings.Builder
	prefs.WriteString("// Written by KomaruGram at every start of a Mini App.\n")
	write := func(name string, value any) {
		encoded, _ := json.Marshal(value)
		fmt.Fprintf(&prefs, "user_pref(%q, %s);\n", name, encoded)
	}
	for _, pref := range firefoxPrefs {
		write(pref.name, pref.value)
	}
	if own {
		for _, pref := range firefoxPagePrefs {
			write(pref.name, pref.value)
		}
	}
	window, _ := json.Marshal(map[string]any{
		"chrome://browser/content/browser.xhtml": map[string]any{
			"main-window": map[string]string{
				"width":    strconv.Itoa(page.Width),
				"height":   strconv.Itoa(page.Height),
				"sizemode": "normal",
			},
		},
	})
	for path, data := range map[string]string{
		filepath.Join(profile, "user.js"):                  prefs.String(),
		filepath.Join(profile, "chrome", "userChrome.css"): userChrome,
		filepath.Join(profile, "xulstore.json"):            string(window),
	} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			return fmt.Errorf("seed browser profile: %w", err)
		}
	}
	return nil
}

// firefoxArgs are the switches that start Firefox on profile dir, with its
// WebDriver BiDi endpoint on a port of its choosing. It opens a blank page:
// the page itself comes once the shim is in place.
func firefoxArgs(dir string) []string {
	return []string{
		"--profile", dir,
		// A process of its own, even while the user's Firefox runs.
		"--no-remote",
		"--remote-debugging-port=0",
		"about:blank",
	}
}

// bidiPortFile is where Firefox writes the address of its BiDi endpoint,
// in the profile.
const bidiPortFile = "WebDriverBiDiServer.json"

// readBiDiPort reads the port out of bidiPortFile.
func readBiDiPort(data []byte) (string, bool) {
	var server struct {
		Port int `json:"ws_port"`
	}
	if json.Unmarshal(data, &server) != nil || server.Port <= 0 {
		return "", false
	}
	return strconv.Itoa(server.Port), true
}

// checkFirefoxNotRunning reports whether a Firefox already holds this
// profile, as checkNotRunning does for Chromium: a second one on it would
// stop at Firefox's own message that the profile is in use.
func checkFirefoxNotRunning(profile string) error {
	path := filepath.Join(profile, bidiPortFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if port, ok := readBiDiPort(data); ok {
		client := http.Client{Timeout: time.Second}
		if resp, err := client.Get("http://127.0.0.1:" + port + "/"); err == nil {
			resp.Body.Close()
			return fmt.Errorf("this Mini App is already open in another window")
		}
	}
	// Nobody answered, so the file is what an earlier run left behind.
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// bidi is a page of Firefox, driven over WebDriver BiDi.
type bidi struct {
	rpc     *rpc
	bridge  *Bridge
	context string // the page's browsing context
	window  string // the window it is in

	// mu guards contexts: the URLs the browsing contexts of the page —
	// the page and the frames it embeds — were last opened on. A context
	// is what an Event's Frame names. popups are the contexts the page
	// asked to have opened in a new window, as window.open builds one:
	// the client is asked of the URL each starts on, and the popup is
	// closed, as the WebView of Windows does of every new window.
	mu       sync.Mutex
	contexts map[string]string
	popups   map[string]bool
	// embed, when set, is told of every page the site moves to: the
	// driver of a site embedded in a window of the client's own
	// (embed_x11.go). A Mini App's window has none.
	embed func(EmbedState)
	// entries and at are the ledger of the embedded site's history: the
	// addresses the page's top context was opened on, in order, and
	// which one it is on. WebDriver BiDi has nowhere to ask the browser
	// for its session history, so the ledger is kept of what happens.
	entries []string
	at      int
}

// connectBiDi waits for the BiDi endpoint, starts a session, installs the
// shim when transport is set, and opens url.
func connectBiDi(ctx context.Context, b *Bridge, url string, transport bool) (protocol, error) {
	started := time.Now()
	port, err := waitForPort(ctx, b, filepath.Join(b.profile, bidiPortFile), readBiDiPort)
	if err != nil {
		return nil, fmt.Errorf("Firefox port after %v: %w", time.Since(started).Round(time.Millisecond), err)
	}
	portReady := time.Now()
	p := &bidi{bridge: b, contexts: map[string]string{}, popups: map[string]bool{}}
	p.rpc, err = dialRPC(ctx, "ws://127.0.0.1:"+port+"/session", true, p.event)
	connected := time.Now()
	portWait := portReady.Sub(started).Round(time.Millisecond)
	dial := connected.Sub(portReady).Round(time.Millisecond)
	if err != nil {
		return nil, fmt.Errorf("connect to Firefox (port %v, WebSocket %v): %w", portWait, dial, err)
	}
	b.watch(ctx, p.rpc)
	err = p.newSession(ctx)
	session := time.Since(connected).Round(time.Millisecond)
	if err == nil {
		err = p.start(ctx, url, transport)
	}
	if err != nil {
		total := time.Since(started).Round(time.Millisecond)
		p.close()
		return nil, fmt.Errorf("Firefox startup (port %v, WebSocket %v, session.new %v, total %v): %w", portWait, dial, session, total, err)
	}
	return p, nil
}

// event takes what the page and its frames tell, on the reading goroutine:
// where they are, and what the page's own script sends. Commands must not be
// waited for here — the answers come on this same goroutine.
func (p *bidi) event(session, method string, params json.RawMessage) {
	switch method {
	case "script.message":
		var message struct {
			Channel string `json:"channel"`
			Data    struct {
				Value string `json:"value"`
			} `json:"data"`
			Source struct {
				// Context is the browsing context the message
				// came from, named so in a script message's
				// source.
				Context string `json:"context"`
			} `json:"source"`
		}
		if json.Unmarshal(params, &message) != nil || message.Channel != channelName {
			return
		}
		frame := message.Source.Context
		if frame == "" {
			// A realm of no page, as a worker's; it has nothing of
			// the transport to answer.
			return
		}
		p.mu.Lock()
		url := p.contexts[frame]
		p.mu.Unlock()
		p.bridge.message(message.Data.Value, frame, originOf(url))
	case "browsingContext.contextCreated", "browsingContext.navigationStarted", "browsingContext.domContentLoaded", "browsingContext.load":
		var context struct {
			Context string `json:"context"`
			URL     string `json:"url"`
			// Parent tells a frame of the page; a top-level context
			// has none. OriginalOpener is what a window the page
			// asked for names the context that opened it.
			Parent         *string `json:"parent"`
			OriginalOpener *string `json:"originalOpener"`
		}
		if json.Unmarshal(params, &context) != nil || context.Context == "" {
			return
		}
		p.mu.Lock()
		popup := p.popups[context.Context]
		// A window the page asked to have opened starts on about:blank
		// and tells its URL as its navigation starts; a context of no
		// page — as the new tab of the window it is opened in — is
		// left alone.
		if !popup && method == "browsingContext.contextCreated" &&
			context.Parent == nil && context.OriginalOpener != nil && *context.OriginalOpener != "" &&
			context.Context != p.context {
			p.popups[context.Context] = true
			popup = true
		}
		// The URL is asked of the client once, by the first one that is
		// a page's own rather than the blank the window starts on, and
		// the popup is closed with it.
		if popup && context.URL != "" && context.URL != "about:blank" {
			delete(p.popups, context.Context)
		} else if context.URL != "" {
			p.contexts[context.Context] = context.URL
		}
		top := context.Context == p.context
		p.mu.Unlock()
		if popup {
			if context.URL != "" && context.URL != "about:blank" {
				p.popupAsk(context.Context, context.URL)
			}
			return
		}
		// Where the page's main frame started to move is what the client
		// catches a login link by, the sooner the better: the page it
		// moved from has not loaded the link's own page yet.
		if top && method == "browsingContext.navigationStarted" && context.URL != "" {
			p.bridge.navigated(context.URL)
		}
		// A page the embedded site has finished opening on is taken
		// into the ledger, and told of: the state is asked of the
		// browser, whose answers come on this goroutine, so on one of
		// its own.
		if top && (method == "browsingContext.domContentLoaded" || method == "browsingContext.load") && context.URL != "" {
			p.mu.Lock()
			p.visit(context.URL)
			notify := p.embed
			p.mu.Unlock()
			if notify != nil {
				go p.tellEmbed()
			}
		}
	}
}

// popupAsk tells the client of the URL a popup the page asked to have
// opened starts on, and closes the popup, on a goroutine of its own: the
// connection's reading loop must not wait for the answer.
func (p *bidi) popupAsk(id, url string) {
	p.bridge.windowAsk(url)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = p.rpc.call(ctx, "browsingContext.close", map[string]any{"context": id})
	}()
}

// sessionTimeout is how long Firefox has to answer session.new, which it does
// once it has started: a cold start takes about ten seconds in a virtual
// machine on Haiku.
const sessionTimeout = 40 * time.Second

func (p *bidi) newSession(ctx context.Context) error {
	// A session over BiDi alone dismisses no dialog of the page's: the
	// Mini App's alert and confirm stay for the user to answer.
	session, err := p.rpc.callWithin(ctx, sessionTimeout, "session.new", map[string]any{
		"capabilities": map[string]any{
			"alwaysMatch": map[string]any{
				"unhandledPromptBehavior": map[string]any{"default": "ignore"},
			},
		},
	})
	if err != nil {
		return err
	}
	return checkGecko(session)
}

func (p *bidi) start(ctx context.Context, url string, transport bool) error {
	if _, err := p.rpc.call(ctx, "session.subscribe", map[string]any{
		"events": []string{
			"script.message",
			// The browsing contexts tell where the page and the frames
			// it embeds are, which the events of the page's own script
			// are told to have come from. A navigation starts before
			// any script of the page's own runs, so its URL is where
			// the page's first messages are told to have come from.
			"browsingContext.contextCreated",
			"browsingContext.navigationStarted",
			"browsingContext.domContentLoaded",
			"browsingContext.load",
		},
	}); err != nil {
		return err
	}
	result, err := p.rpc.call(ctx, "browsingContext.getTree", map[string]any{"maxDepth": 0})
	if err != nil {
		return err
	}
	var tree struct {
		Contexts []struct {
			Context      string `json:"context"`
			ClientWindow string `json:"clientWindow"`
			URL          string `json:"url"`
		} `json:"contexts"`
	}
	if err := json.Unmarshal(result, &tree); err != nil {
		return err
	}
	if len(tree.Contexts) == 0 {
		return fmt.Errorf("Firefox opened no page")
	}
	p.context, p.window = tree.Contexts[0].Context, tree.Contexts[0].ClientWindow
	p.contexts[p.context] = tree.Contexts[0].URL
	if transport {
		if _, err := p.rpc.call(ctx, "script.addPreloadScript", map[string]any{
			"functionDeclaration": bidiShim,
			"arguments": []any{map[string]any{
				"type":  "channel",
				"value": map[string]any{"channel": channelName},
			}},
		}); err != nil {
			return err
		}
	}
	_, err = p.rpc.call(ctx, "browsingContext.navigate", map[string]any{
		"context": p.context,
		"url":     url,
		"wait":    "none",
	})
	return err
}

// checkGecko turns down a Firefox older than minFirefox by the version of
// its engine it gave for the session, "153.4.0" for Waterfox 6.7.5: the
// version a browser started through a launcher script could not be told
// before.
func checkGecko(session json.RawMessage) error {
	var reply struct {
		Capabilities struct {
			BrowserVersion string `json:"browserVersion"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(session, &reply); err != nil {
		return err
	}
	if v := parseVersion(reply.Capabilities.BrowserVersion); len(v) > 0 && v[0] < minFirefox {
		return ErrOldFirefox
	}
	return nil
}

func (p *bidi) eval(ctx context.Context, expression string, value bool) (string, error) {
	result, err := p.rpc.call(ctx, "script.evaluate", map[string]any{
		"expression":      expression,
		"target":          map[string]any{"context": p.context},
		"awaitPromise":    value,
		"resultOwnership": "none",
	})
	if err != nil || !value {
		return "", err
	}
	// An exception in the page is not an error of the bridge's, as with
	// the DevTools protocol: there is no value to return.
	var evaluated struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(result, &evaluated); err != nil {
		return "", err
	}
	text, _ := evaluated.Result.Value.(string)
	return text, nil
}

func (p *bidi) evalIn(ctx context.Context, frame, expression string) error {
	_, err := p.rpc.call(ctx, "script.evaluate", map[string]any{
		"expression":      expression,
		"target":          map[string]any{"context": frame},
		"awaitPromise":    false,
		"resultOwnership": "none",
	})
	return err
}

func (p *bidi) frameOrigin(frame string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	url, ok := p.contexts[frame]
	return originOf(url), ok && originOf(url) != ""
}

func (p *bidi) pageOrigin() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return originOf(p.contexts[p.context])
}

func (p *bidi) navigate(ctx context.Context, url string) error {
	_, err := p.rpc.call(ctx, "browsingContext.navigate", map[string]any{
		"context": p.context,
		"url":     url,
		"wait":    "none",
	})
	return err
}

// goBack, goForward and reload drive the page of the embedded site, as
// the panel's controls ask them. A traversal beyond the history's ends
// does nothing, as a browser's own back and forward do.
func (p *bidi) goBack(ctx context.Context) error    { return p.traverse(ctx, -1) }
func (p *bidi) goForward(ctx context.Context) error { return p.traverse(ctx, 1) }

func (p *bidi) traverse(ctx context.Context, delta int) error {
	_, err := p.rpc.call(ctx, "browsingContext.traverseHistory", map[string]any{
		"context": p.context,
		"delta":   delta,
	})
	return err
}

func (p *bidi) reload(ctx context.Context) error {
	_, err := p.rpc.call(ctx, "browsingContext.reload", map[string]any{
		"context": p.context,
	})
	return err
}

// setEmbed tells the protocol who to tell of the embedded site's page.
func (p *bidi) setEmbed(notify func(EmbedState)) {
	p.mu.Lock()
	p.embed = notify
	p.mu.Unlock()
}

// tellEmbed tells of where the embedded site's page is, and what its
// history allows, on a goroutine of its own: the state is asked of the
// browser, whose answers come on the connection's reading goroutine,
// which must not wait for them.
func (p *bidi) tellEmbed() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	state, err := p.state(ctx)
	if err != nil {
		return
	}
	p.mu.Lock()
	notify := p.embed
	p.mu.Unlock()
	if notify != nil {
		notify(state)
	}
}

// state is where the embedded site's page is, and what its history
// allows. The address is the browser's own word, taken also into the
// ledger, which is what the history allows is told by as well: the
// page's own history.length counts the blank the window starts on —
// no page to go to — so it is the ledger's count that says whether
// anything is to go forward to, not the page's.
func (p *bidi) state(ctx context.Context) (EmbedState, error) {
	result, err := p.rpc.call(ctx, "browsingContext.getTree", map[string]any{"maxDepth": 0})
	if err != nil {
		return EmbedState{}, err
	}
	var tree struct {
		Contexts []struct {
			Context string `json:"context"`
			URL     string `json:"url"`
		} `json:"contexts"`
	}
	if err := json.Unmarshal(result, &tree); err != nil {
		return EmbedState{}, err
	}
	var url string
	for _, context := range tree.Contexts {
		if context.Context == p.context {
			url = context.URL
			break
		}
	}
	if url == "" {
		return EmbedState{}, fmt.Errorf("Firefox did not tell where the page is")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.visit(url)
	return EmbedState{URL: url, CanBack: p.at > 0, CanForward: p.at < len(p.entries)-1}, nil
}

// visit takes the page's having been opened on url into the ledger. An
// address the ledger holds beside the one it is on is a move in the
// history — a traversal — and one it does not is another page, which
// drops whatever the history held to go forward to. A page told of the
// ledger's own reading is right in every browsing a page does itself;
// a SPA that pushes addresses without a document can leave it behind,
// and a traversal the ledger did not see does nothing, as a browser's
// own would.
//
// It runs with p.mu held.
func (p *bidi) visit(url string) {
	// The blank the window starts on is no page to go back to: the page
	// the panel opens takes its place.
	if url == "" || url == "about:blank" {
		return
	}
	switch {
	case len(p.entries) == 0:
		p.entries = []string{url}
		p.at = 0
	case p.entries[p.at] == url:
		// The page it is on: a reload, or the same document.
	case p.at+1 < len(p.entries) && p.entries[p.at+1] == url:
		p.at++
	case p.at > 0 && p.entries[p.at-1] == url:
		p.at--
	default:
		p.entries = append(p.entries[:p.at+1], url)
		p.at++
	}
}

// length is how many entries the page's history holds, as the page
// itself knows.
func (p *bidi) length(ctx context.Context) (int, bool) {
	result, err := p.rpc.call(ctx, "script.evaluate", map[string]any{
		"expression":      "history.length",
		"target":          map[string]any{"context": p.context},
		"awaitPromise":    false,
		"resultOwnership": "none",
	})
	if err != nil {
		return 0, false
	}
	var evaluated struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
	}
	if json.Unmarshal(result, &evaluated) != nil {
		return 0, false
	}
	count, ok := evaluated.Result.Value.(float64)
	return int(count), ok
}

func (p *bidi) windowSize(ctx context.Context) (width, height int, err error) {
	result, err := p.rpc.call(ctx, "browser.getClientWindows", nil)
	if err != nil {
		return 0, 0, err
	}
	var reply struct {
		ClientWindows []struct {
			ClientWindow  string `json:"clientWindow"`
			Width, Height int
		} `json:"clientWindows"`
	}
	if err := json.Unmarshal(result, &reply); err != nil {
		return 0, 0, err
	}
	for _, window := range reply.ClientWindows {
		if window.ClientWindow == p.window {
			return window.Width, window.Height, nil
		}
	}
	return 0, 0, fmt.Errorf("Firefox did not tell the size of the page's window")
}

// setWindowBounds needs Firefox 151, which added
// browser.setClientWindowState.
func (p *bidi) setWindowBounds(ctx context.Context, left, top, width, height int) error {
	if p.window == "" {
		return fmt.Errorf("Firefox did not tell which window the page is in")
	}
	set := func(bounds map[string]any) error {
		bounds["clientWindow"] = p.window
		bounds["state"] = "normal"
		_, err := p.rpc.call(ctx, "browser.setClientWindowState", bounds)
		return err
	}
	// A window that may not place itself should still be given its size.
	if err := set(map[string]any{"width": width, "height": height, "x": left, "y": top}); err != nil {
		return set(map[string]any{"width": width, "height": height})
	}
	return nil
}

// shutdown asks Firefox to close, which it does as its own quit: the
// profile is written out.
func (p *bidi) shutdown(ctx context.Context) error {
	return p.rpc.send(ctx, "browser.close", nil)
}

func (p *bidi) close() { p.rpc.close() }
