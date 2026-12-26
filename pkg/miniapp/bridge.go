// SPDX-License-Identifier: Unlicense OR MIT

// Package miniapp drives Telegram Mini Apps through Chromium, Firefox,
// Edge WebView2 or Apple WebKit. A script installed at document start
// provides TelegramWebviewProxy.postEvent. The client sends events back
// through Telegram.WebView.receiveEvent and launch parameters in the URL
// fragment. App profiles are isolated from the user's browser.
package miniapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"komarugram/pkg/program"
)

// bindingName is the CDP binding the injected shim calls. It is deliberately
// obscure: the page should reach the client through the documented proxy, not
// by guessing this name.
const bindingName = "__tgWebviewProxyPostEvent"

// windowOpenEvent is the event the shim's own window.open override sends:
// a link the page asked to have opened in a new window, which the client
// decides about. It is deliberately obscure, as the binding's name is: a
// page reaching the client through it is not the transport's design.
const windowOpenEvent = "__komarugram_window_open"

// proxy is the object the Mini App SDK looks for, sending each event through
// SEND as JSON. window.open is overridden to the same end: in the browsers
// driven over their protocols a new window is not the page's to open — its
// URL is sent to the client instead, as the WebView of Windows hands every
// new window to the client. A target of the page itself is a navigation,
// and stays one.
const proxy = `
window.TelegramWebviewProxy = {
  postEvent: function (eventType, eventData) {
    SEND(JSON.stringify({eventType: eventType, eventData: eventData}));
  }
};
window.open = function (url, target) {
  url = String(url);
  if (target === '_self' || target === '_top') {
    location.href = url;
    return window;
  }
  SEND(JSON.stringify({eventType: '` + windowOpenEvent + `', eventData: url}));
  return null;
};
`

var (
	// shim runs before any script of the page, which is when the Mini App
	// SDK looks for its transport. It sends through the CDP binding.
	shim = strings.ReplaceAll(proxy, "SEND", bindingName)
	// bidiShim is the shim as a BiDi preload script: a function given the
	// channel to send through.
	bidiShim = "(send) => {" + strings.ReplaceAll(proxy, "SEND", "send") + "}"
)

// Event is one message from the page. Frame names the frame it came from,
// to send back to with SendTo, and Origin is that frame's origin, told by
// the browser rather than the page.
type Event struct {
	Type string
	Data string
	// Frame names the frame that sent it: SendTo delivers there.
	Frame string
	// Origin is the scheme://host of the frame that sent it.
	Origin string
	At     time.Time
}

// Params are the launch parameters a client puts in the URL fragment.
type Params struct {
	InitData    string // as returned by messages.requestWebView
	Version     string
	Platform    string
	ThemeParams string // JSON
	// Extra is more of the fragment, as a client got it from Telegram and
	// escaped as it was: launch fields this package does not know, such as
	// tgWebAppStartParam.
	Extra string
}

// Storage decides what a Mini App leaves behind and who may read it.
type Storage int

const (
	// Ephemeral gives every launch a profile of its own, removed on Close.
	// Nothing survives the window being closed.
	Ephemeral Storage = iota
	// PerApp keeps one profile per Mini App of an account: what an app stores it
	// finds again next time, and no other app, nor the same app under another
	// account, can reach it.
	PerApp
	// Shared keeps one profile for every Mini App of an account, which is what
	// an official client does.
	Shared
	// Sites keeps the sites shown inside the client's window (OpenEmbedded),
	// one profile for each engine, every account's. It is no choice for a
	// Mini App.
	Sites
)

// Profile says where a Mini App's browsing data lives.
//
// A Mini App is an ordinary web application: it writes cookies and localStorage
// and expects them back. Official clients let it. Telegram Desktop hands every
// bot webview the same storage id (resolveStorageIdBots), keeps it in the
// account directory as wvbots and clears it only on logout; Telegram for
// Android runs its webview with DOM storage, databases and third-party cookies
// enabled and flushes the cookie jar to disk. So Shared is what an official
// client does, PerApp is stricter than any of them — one bot cannot read what
// another left — and Ephemeral, the zero value, keeps nothing at all.
type Profile struct {
	Storage Storage

	// Root is where persistent profiles are kept. Empty means a directory under
	// the user's cache directory.
	Root string

	// App identifies the Mini App — in a real client, the bot it belongs to.
	// PerApp needs it; the other modes ignore it.
	App string

	// Account identifies whose profiles these are, under PerApp and Shared. Empty
	// names a single unnamed account, which is enough while there is only one.
	Account string
}

// root is where persistent profiles are kept: Root, or a directory under
// the user's cache directory.
func (p Profile) root() (string, error) {
	if p.Root != "" {
		return p.Root, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "gio-kitchen", "miniapp"), nil
}

// resolve returns the directory to launch the browser on and whether that
// directory is this launch's alone. A throwaway profile is made in tmp, the
// system's temporary directory when it is "".
func (p Profile) resolve(tmp string) (dir string, ephemeral bool, err error) {
	if p.Storage == Ephemeral {
		dir, err = os.MkdirTemp(tmp, "kitchen-miniapp-")
		return dir, true, err
	}
	root, err := p.root()
	if err != nil {
		return "", false, err
	}
	switch p.Storage {
	case PerApp:
		if p.App == "" {
			return "", false, fmt.Errorf("a per-app profile needs an app to name it after")
		}
		// What older versions kept in apps/<app>, shared by the accounts, is left
		// behind: which account's it is cannot be told, and Mini Apps mostly rest on
		// the Telegram account, not on what they store.
		dir = filepath.Join(root, "apps", profileKey(p.Account), profileKey(p.App))
	case Shared:
		dir = filepath.Join(root, "shared", profileKey(p.Account))
	case Sites:
		dir = filepath.Join(root, "sites", profileKey(p.App))
	default:
		return "", false, fmt.Errorf("unknown storage mode %d", p.Storage)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", false, err
	}
	return dir, false, nil
}

// profileKey turns an identifier into one directory name. Bot and account ids
// are plain numbers, but nothing here guarantees that, so anything else is
// hashed rather than flattened into a name that another key could also produce
// — or into one that climbs out of the root.
func profileKey(id string) string {
	if id == "" {
		return "default"
	}
	safe := id != "." && id != ".."
	for _, r := range id {
		if !(r == '-' || r == '_' || r == '.' ||
			(r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
			safe = false
			break
		}
	}
	if safe {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:8])
}

// Bridge is one running Mini App: a browser process, a connection to it and
// the two halves of the Telegram transport.
type Bridge struct {
	releaseProfile func()
	browser        *exec.Cmd
	profile        string
	ephemeral      bool
	exited         chan struct{}
	proto          protocol
	cancel         context.CancelFunc
	// handsOff says the process started handed its work to another and
	// is gone: Firefox on Windows starts as a launcher that spawns the
	// browser and exits. The browser is held by a job (holdTree), its
	// life told by the connection ending, and it is closed by the
	// protocol, not by a signal to a process that is already dead.
	handsOff bool
	// AppKit runs on the thread that may be waiting for this Gio window.
	// Its close is queued by proto.close, with no child process to wait on.
	mainThread bool
	// endTree drops the job that holds the browser's process tree.
	endTree func()

	mu     sync.Mutex
	events []Event
	// navigations are the URLs the page's main frame was opened on.
	navigations []string
	// windowAsks are the URLs the page asked to have opened in a new
	// window, oldest first: a link the client is to decide about, not
	// the page.
	windowAsks []string
	err        error
	closed     bool
}

// protocol is how the bridge drives the browser: the DevTools protocol of a
// Chromium-based one (cdp.go) or WebDriver BiDi of Firefox (bidi.go).
type protocol interface {
	// eval runs an expression in the page. With value set it waits for a
	// promise and returns the value, when it is a string.
	eval(ctx context.Context, expression string, value bool) (string, error)
	// evalIn runs an expression in one frame of the page, the frame an
	// Event's Frame names; it fails when that frame is gone.
	evalIn(ctx context.Context, frame, expression string) error
	// frameOrigin reports the origin of the frame an Event's Frame names,
	// and whether it is still there: a frame that navigated is a page the
	// Event did not come from.
	frameOrigin(frame string) (origin string, ok bool)
	// pageOrigin is the origin of the page's main frame.
	pageOrigin() string
	// navigate opens the page's main frame on url.
	navigate(ctx context.Context, url string) error
	windowSize(ctx context.Context) (width, height int, err error)
	setWindowBounds(ctx context.Context, left, top, width, height int) error
	// shutdown asks the browser to close; Close waits for it to exit.
	shutdown(ctx context.Context) error
	close()
}

// Open starts the browser on url and installs the bridge. profile decides what
// the Mini App is allowed to keep between launches; its zero value keeps
// nothing.
func Open(ctx context.Context, url string, params Params, profile Profile) (*Bridge, error) {
	// The fragment carries the launch parameters, exactly as a webview would
	// receive them.
	return launch(ctx, url+"#"+params.Fragment(), profile, Page{Width: 420, Height: 720}, true)
}

// Page is how OpenPage shows a page of the client's own.
type Page struct {
	// Width and Height are the size of the window, in the browser's pixels.
	Width, Height int
	// Args are more switches for a Chromium-based browser; Firefox takes
	// none.
	Args []string
	// Env is more of the environment the browser runs with. A page shown
	// inside a window of the client's own on X11 needs its browser's
	// window there, whatever the session's own display server is: a
	// Chromium is told by --ozone-platform, and Firefox by GDK_BACKEND.
	Env []string
}

// OpenSite starts the browser on url in a window of its own, without the
// launch parameters of a Mini App but with the transport the login widget of
// oauth.telegram.org speaks — TelegramWebviewProxy, which any page of the
// site and the widget it embeds can reach the client through — on the
// profile given: for a page of a site the client opens in the browser of its
// Mini Apps rather than the user's own, which keeps what it keeps between
// launches. A page the client itself shows, such as a video player, keeps
// nothing (Profile's zero value) and needs no transport: OpenPage.
func OpenSite(ctx context.Context, url string, profile Profile, page Page) (*Bridge, error) {
	return launch(ctx, url, profile, page, true)
}

// OpenPage starts the browser on url in a window of its own, without the
// Telegram transport: for a page the client itself shows in the browser,
// such as a video player. Eval reaches the page.
func OpenPage(ctx context.Context, url string, page Page) (*Bridge, error) {
	return launch(ctx, url, Profile{}, page, false)
}

// tidyOnce removes what the pages of an earlier run were to leave behind.
var tidyOnce sync.Once

// launch starts the browser on url with profile and attaches to the page,
// installing the Telegram transport when transport is set: the proxy the
// page reaches the client through, before any script of the page's own runs,
// in every frame of it.
func launch(ctx context.Context, url string, profile Profile, page Page, transport bool) (*Bridge, error) {
	chosen := findBrowser()
	if !chosen.found {
		if choice := BrowserChoice(); choice != "" {
			return nil, fmt.Errorf("%s names %q, which is neither a program nor an installed flatpak",
				BrowserEnv, choice)
		}
		return nil, fmt.Errorf("no Chromium-based browser or Firefox found")
	}
	tmp := ""
	if name := snapName(chosen.ref); !chosen.flatpak && name != "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		root, err := profile.root()
		if err != nil {
			return nil, err
		}
		profile.Root = snapRoot(home, name, root)
		tmp = filepath.Join(filepath.Dir(profile.Root), "tmp")
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			return nil, err
		}
	}
	dir, ephemeral, release, err := profile.acquire(tmp)
	if err != nil {
		return nil, err
	}
	discard := func() {
		release()
		if ephemeral {
			os.RemoveAll(dir)
		}
	}

	if chosen.engine == engineAndroid {
		tidyOnce.Do(func() { tidyProfiles(profile.Root) })
		bridge, err := launchWebView(ctx, url, dir, ephemeral, transport)
		if err != nil {
			discard()
			return nil, err
		}
		bridge.releaseProfile = release
		return bridge, nil
	}
	if chosen.engine == engineWebKit {
		bridge, err := launchWebKit(ctx, url, dir, ephemeral, page, transport)
		if err != nil {
			discard()
		}
		return bridge, err
	}
	if chosen.engine == engineWebView2 {
		bridge, err := launchWebView2(ctx, chosen, url, dir, ephemeral, page, transport, 0)
		if err != nil {
			discard()
			return nil, err
		}
		bridge.releaseProfile = release
		return bridge, nil
	}

	firefox := chosen.engine == engineFirefox
	// On Windows the program started is Firefox's launcher, which spawns
	// the browser and exits: the tree is held by a job, and the bridge
	// learns the browser's death from its connection.
	handsOff := firefox && runtime.GOOS == "windows"
	var args []string
	if firefox {
		err = seedFirefoxProfile(dir, page, !transport)
		if err == nil {
			err = checkFirefoxNotRunning(dir)
		}
		args = firefoxArgs(dir)
	} else {
		err = seedProfile(dir)
		if err == nil {
			err = checkNotRunning(dir)
		}
		args = chromiumArgs(url, dir, page, transport)
	}
	if err != nil {
		discard()
		return nil, err
	}

	ctx, cancel := context.WithCancel(ctx)
	bridge := &Bridge{
		profile:        dir,
		releaseProfile: release,
		ephemeral:      ephemeral,
		exited:         make(chan struct{}),
		cancel:         cancel,
	}
	prog, pre := chosen.command(dir)
	bridge.browser = program.Command(prog, append(pre, args...)...)
	if page.Env != nil {
		bridge.browser.Env = append(os.Environ(), page.Env...)
	}
	if err := bridge.browser.Start(); err != nil {
		cancel()
		discard()
		return nil, fmt.Errorf("start browser: %w", err)
	}
	bridge.handsOff = handsOff
	if handsOff {
		if closer, err := holdTree(bridge.browser); err == nil {
			bridge.endTree = closer
		}
	}
	// One waiter owns the process: Close and the launch both need to know when
	// it is gone, and only one of them may call Wait.
	go func() {
		_ = bridge.browser.Wait()
		close(bridge.exited)
	}()

	if firefox {
		bridge.proto, err = connectBiDi(ctx, bridge, url, transport)
	} else {
		bridge.proto, err = connectCDP(ctx, bridge, url, transport)
	}
	if err != nil {
		bridge.Close()
		return nil, err
	}
	return bridge, nil
}

func (p Params) Fragment() string {
	fields := []string{}
	add := func(key, value string) {
		if value != "" {
			fields = append(fields, key+"="+value)
		}
	}
	// InitData is itself a query string, so the caller passes it already
	// escaped; the rest are plain tokens.
	add("tgWebAppData", p.InitData)
	add("tgWebAppVersion", p.Version)
	add("tgWebAppPlatform", p.Platform)
	add("tgWebAppThemeParams", p.ThemeParams)
	if p.Extra != "" {
		fields = append(fields, p.Extra)
	}
	return strings.Join(fields, "&")
}

// Send delivers an event to the Mini App. data must be a JavaScript
// expression, usually a JSON object literal.
func (b *Bridge) Send(ctx context.Context, eventType, data string) error {
	if data == "" {
		data = "null"
	}
	if err := b.usable(); err != nil {
		return err
	}
	_, err := b.proto.eval(ctx, fmt.Sprintf("window.Telegram.WebView.receiveEvent(%q, %s)", eventType, data), false)
	return err
}

// SendTo delivers an event to one frame of the page: the frame an Event's
// Frame names, which must still be at the origin the Event reported. A page
// that navigated meanwhile is not the one the answer is for — as a login the
// page asked for, whose result is worth stealing. data must be a JavaScript
// expression, usually a JSON object literal.
func (b *Bridge) SendTo(ctx context.Context, frame, origin, eventType, data string) error {
	if data == "" {
		data = "null"
	}
	if err := b.usable(); err != nil {
		return err
	}
	if at, ok := b.proto.frameOrigin(frame); !ok || at != origin {
		return fmt.Errorf("the page that asked is gone")
	}
	if to, ok := b.proto.(interface {
		deliver(frame, eventType, data string) error
	}); ok {
		return to.deliver(frame, eventType, data)
	}
	return b.proto.evalIn(ctx, frame, fmt.Sprintf("window.Telegram.WebView.receiveEvent(%q, %s)", eventType, data))
}

// View is the page as the client places it in its own window, nil where the
// page has a window of its own: everywhere but on Android. changed is called
// when what View tells has, on a thread that is not to wait.
func (b *Bridge) View(changed func(EmbedState)) *Embed {
	if hosted, ok := b.proto.(interface {
		embed(changed func(EmbedState)) embedDriver
	}); ok {
		return &Embed{driver: hosted.embed(changed)}
	}
	return nil
}

// PageOrigin is the origin of the page's main frame, as it last navigated.
func (b *Bridge) PageOrigin() string {
	if err := b.usable(); err != nil {
		return ""
	}
	return b.proto.pageOrigin()
}

// Navigations are the URLs the page's main frame has been opened on, in the
// order they came. Fragment navigations of a document are not among them.
func (b *Bridge) Navigations() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.navigations...)
}

// Navigate opens the page's main frame on url, in the same window.
func (b *Bridge) Navigate(ctx context.Context, url string) error {
	if err := b.usable(); err != nil {
		return err
	}
	return b.proto.navigate(ctx, url)
}

// Eval runs an expression in the Mini App and returns its value as a string.
// It is what a client uses to inspect or adjust the page directly — drawing
// the header and main button inside the page, for instance, since they cannot
// be drawn around someone else's window. A promise is waited for, and its
// value returned.
func (b *Bridge) Eval(ctx context.Context, expression string) (string, error) {
	if err := b.usable(); err != nil {
		return "", err
	}
	return b.proto.eval(ctx, expression, true)
}

// WindowSize reads the window's size from the browser's protocol, including
// its frame. Unlike JavaScript's outerWidth and outerHeight, these values
// are not changed by a browser's fingerprinting protection.
func (b *Bridge) WindowSize(ctx context.Context) (width, height int, err error) {
	if err := b.usable(); err != nil {
		return 0, 0, err
	}
	return b.proto.windowSize(ctx)
}

// SetWindowBounds moves and resizes the window the page is in, in the
// screen's device-independent pixels, the ones window.screen measures. A
// window manager may keep a window from placing itself, as Wayland does; the
// size still applies.
func (b *Bridge) SetWindowBounds(ctx context.Context, left, top, width, height int) error {
	if err := b.usable(); err != nil {
		return err
	}
	return b.proto.setWindowBounds(ctx, left, top, width, height)
}

func (b *Bridge) usable() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return fmt.Errorf("bridge is closed")
	}
	return nil
}

// Events returns everything the Mini App has sent so far.
func (b *Bridge) Events() []Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Event(nil), b.events...)
}

// Err reports why the bridge stopped working, if it did.
func (b *Bridge) Err() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.err
}

// Running reports whether the browser window is still open.
func (b *Bridge) Running() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	if b.handsOff {
		// The process started was the launcher's, and is gone: the
		// browser is alive while its connection is.
		return b.err == nil
	}
	select {
	case <-b.exited:
		return false
	default:
		return true
	}
}

// Close stops the browser. A throwaway profile goes with it; a persistent one
// stays, holding whatever the Mini App stored.
func (b *Bridge) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	b.mu.Unlock()

	if !b.mainThread {
		b.stopBrowser()
	}
	b.cancel()
	if b.proto != nil {
		b.proto.close()
	}
	if b.endTree != nil {
		// A tree already gone is nothing; one that stayed is ended.
		b.endTree()
		b.endTree = nil
	}
	if b.releaseProfile != nil {
		b.releaseProfile()
	}
	if b.ephemeral {
		_ = os.RemoveAll(b.profile)
	}
}

// stopBrowser ends the browser process, giving it every chance to put its
// storage away first.
//
// A browser killed outright never flushes what the Mini App stored, and a
// signal is no better while the browser is still starting up: it arrives before
// the handlers that would make it graceful, and the process dies where it
// stands. The protocol's own shutdown is the browser's own path, and is
// answered as soon as the endpoint is up, so it is what gets asked first.
func (b *Bridge) stopBrowser() {
	if b.proto != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if b.proto.shutdown(ctx) == nil {
			if b.handsOff {
				// The browser is nobody's child to wait on: its
				// word that it closed is the connection ending,
				// which also lets it put its storage away
				// before the profile is taken.
				deadline := time.Now().Add(10 * time.Second)
				for time.Now().Before(deadline) {
					b.mu.Lock()
					err := b.err
					b.mu.Unlock()
					if err != nil {
						break
					}
					time.Sleep(50 * time.Millisecond)
				}
			} else {
				select {
				case <-b.exited:
				case <-ctx.Done():
				}
			}
		}
		cancel()
	}
	if b.handsOff {
		// The launcher is long gone; what it spawned is held by the
		// job, ended in Close once this has had its chance.
		return
	}
	if b.browser == nil || b.browser.Process == nil {
		return
	}
	select {
	case <-b.exited:
		return
	default:
	}
	if err := b.browser.Process.Signal(os.Interrupt); err != nil {
		_ = b.browser.Process.Kill()
	}
	select {
	case <-b.exited:
	case <-time.After(5 * time.Second):
		_ = b.browser.Process.Kill()
		<-b.exited
	}
}

// watch reads the connection until it ends, which is why the bridge
// stopped working unless it was closed.
func (b *Bridge) watch(ctx context.Context, r *rpc) {
	go func() {
		// The connection carries what the page sends: a panic reading it
		// stops the bridge, as an error would, not the process.
		err := func() (err error) {
			defer func() {
				if v := recover(); v != nil {
					err = fmt.Errorf("mini app bridge: panic: %v", v)
				}
			}()
			return r.read(ctx)
		}()
		b.mu.Lock()
		if !b.closed && b.err == nil {
			b.err = err
		}
		b.mu.Unlock()
	}()
}

// message takes what the shim sent: an event as JSON, from the frame the
// browser names. frame is the Event's Frame and origin the frame's origin,
// both told by the browser: the page's own word is not taken for them.
func (b *Bridge) message(payload, frame, origin string) {
	var message struct {
		EventType string `json:"eventType"`
		EventData string `json:"eventData"`
	}
	if json.Unmarshal([]byte(payload), &message) != nil {
		return
	}
	// The shim's own override of window.open is not a Mini App event: the
	// link goes to the client as a window it is to decide about.
	if message.EventType == windowOpenEvent {
		b.windowAsk(message.EventData)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = append(b.events, Event{Type: message.EventType, Data: message.EventData, Frame: frame, Origin: origin, At: time.Now()})
}

// navigated notes that the page's main frame was opened on url, which the
// protocols report: the client catches the page moving to a link that is
// Telegram's to answer, such as a login widget's.
func (b *Bridge) navigated(url string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.navigations = append(b.navigations, url)
}

// windowAsk notes that the page asked for a new window on url — a link it
// wants opened outside itself — which the client decides about: served as
// one of its own (a dApp's connect, a login), or asked of the user.
func (b *Bridge) windowAsk(url string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.windowAsks = append(b.windowAsks, url)
}

// WindowAsks are the URLs the page asked to have opened in a new window,
// oldest first.
func (b *Bridge) WindowAsks() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.windowAsks...)
}

// originOf reads the origin of a URL as Telegram wants it told:
// scheme://host, or scheme://host:port when the port is not the scheme's
// own.
func originOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return ""
	}
	host := u.Hostname()
	if port := u.Port(); port != "" &&
		!((u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80")) {
		host += ":" + port
	}
	return u.Scheme + "://" + host
}

// waitForPort waits for the browser to publish its debugging port in the
// file at path, read by parse, or for it to give up. A browser that exits
// this early has usually handed its window to another process holding the
// same profile.
func waitForPort(ctx context.Context, b *Bridge, path string, parse func([]byte) (string, bool)) (string, error) {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil {
			if port, ok := parse(data); ok {
				return port, nil
			}
		}
		// The launcher of a handed-off browser exits as soon as it has
		// spawned the browser, which is not the browser's death.
		exit := b.exited
		if b.handsOff {
			exit = nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-exit:
			return "", fmt.Errorf("the browser exited without opening a debugging port; " +
				"another window may already hold this profile")
		case <-time.After(50 * time.Millisecond):
		}
	}
	return "", fmt.Errorf("the browser never opened a debugging port")
}
