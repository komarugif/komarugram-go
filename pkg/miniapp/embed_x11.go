// SPDX-License-Identifier: Unlicense OR MIT

//go:build ((linux && !android) || freebsd || openbsd) && !nox11 && !nogio && cgo

package miniapp

// A site beside the news feed is hosted, on X11, in the user's own browser:
// the browser runs as a process of its own — as the Mini Apps' browser does,
// apart from the client's memory and taking nothing of the client's window
// down with it — and its own window is reparented into a window of the
// application's, the way a window manager frames a toplevel. What the
// browser draws it draws with the machine's own GPU, its window keeps the
// clipboard and the input methods, and clicks land in it as in any child
// window. Nothing the application draws can cover it, which is why the
// panel hides it while an overlay would draw over it, as the WebView of
// Windows is hidden.
//
// The browser is whatever Mini Apps would run: a Chromium-based one or
// Firefox, each driven by its own protocol — the DevTools protocol and
// WebDriver BiDi. Where the page is and what its history allows is what
// the panel's controls are drawn by: the DevTools protocol tells it of
// the page's history, and Firefox's BiDi has nowhere to ask, so its page
// keeps a ledger of what happens. Both are forced onto the X server —
// Chrome since 140 picks Wayland where there is one, and Firefox's
// MOZ_ENABLE_WAYLAND no longer works — for a Wayland window cannot be
// reparented into a window of X.

/*
#cgo linux pkg-config: x11
#cgo freebsd openbsd CFLAGS: -I/usr/X11R6/include -I/usr/local/include
#cgo freebsd openbsd LDFLAGS: -L/usr/X11R6/lib -L/usr/local/lib -lX11

#include <stdlib.h>
#include <X11/Xlib.h>
#include <X11/Xatom.h>
#include <X11/Xutil.h>

// The X errors of the calls here are a window gone between two requests, or
// the browser's window already gone: what a call changed tells of it, not
// the error. Xlib's own handler would end the process.
static int kg_ignore_x11(Display *d, XErrorEvent *e) { return 0; }
static void kg_install_ignore_x11(void) { XSetErrorHandler(kg_ignore_x11); }

// The wrapper of an embedded site's window. Its background is none: it
// never clears, so what the client had drawn beneath it stays while the
// browser's window is not drawn over it yet.
static Window kg_create_host(Display *d, Window parent, int x, int y, unsigned int w, unsigned int h) {
	XSetWindowAttributes attrs;
	attrs.background_pixmap = None;
	attrs.border_pixmap = None;
	return XCreateWindow(d, parent, x, y, w, h, 0, CopyFromParent, InputOutput,
		CopyFromParent, CWBackPixmap | CWBorderPixmap, &attrs);
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"slices"
	"sync"
	"time"
	"unsafe"
)

const embeddedOK = true

// embeddedRuntime reports whether a browser to embed a site in was found,
// once the browser search has run: a Chromium-based one or Firefox, either
// of which can be driven where its page is. A machine without one hosts no
// site in its own window, and the panel falls back to the browser's own.
func embeddedRuntime() (ok, known bool) {
	if !browserSearched.Load() {
		return false, false
	}
	switch browserFound.engine {
	case engineChromium, engineFirefox:
	default:
		return false, true
	}
	return browserFound.usable() == nil, true
}

func embeddedRuntimeSearch() {
	if browserSearched.Load() {
		return
	}
	go findBrowser()
}

// xmu guards xdisplay and netWMPID, and is the lock of every call on the
// connection: Xlib allows a display on one thread at a time, so all of the
// calls, of every embedded site, run under it.
var (
	xmu      sync.Mutex
	xdisplay *C.Display
	netWMPID C.Atom
)

// xconn is the X server of the session, the one the client's windows are on:
// what a browser's window is reparented into. One connection serves every
// embedded site of the process, opened once.
type xconn struct {
	d *C.Display
}

// openXConn connects to the X server of the session.
func openXConn() (*xconn, error) {
	xmu.Lock()
	defer xmu.Unlock()
	if xdisplay == nil {
		C.kg_install_ignore_x11()
		d := C.XOpenDisplay(nil)
		if d == nil {
			return nil, errors.New("no X server to embed a site in")
		}
		xdisplay = d
		// The window of a process is asked by the atom every desktop
		// names it with; interned once, kept for the connection.
		netWMPID = xatom(d, "_NET_WM_PID")
	}
	return &xconn{d: xdisplay}, nil
}

// xatom interns name, creating it where there is none yet: a browser tells
// the process of a window by it, whether or not a desktop runs.
//
// It runs with xmu held.
func xatom(d *C.Display, name string) C.Atom {
	cname := C.CString(name)
	defer C.free(unsafe.Pointer(cname))
	return C.XInternAtom(d, cname, 0)
}

// windowOf waits for the browser of pid to show a window of its own, and
// returns it. exited says the browser is already gone.
func (x *xconn) windowOf(pid int, exited <-chan struct{}) (C.Window, error) {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		xmu.Lock()
		window := x.findWindow(pid)
		xmu.Unlock()
		if window != 0 {
			return window, nil
		}
		select {
		case <-exited:
			return 0, errors.New("the browser exited without opening a window")
		case <-time.After(100 * time.Millisecond):
		}
	}
	return 0, errors.New("the browser never opened a window")
}

// findWindow looks for the window the browser's process shows, over the
// whole tree from the root: a window manager may keep a toplevel in a frame
// of its own, so the root's children alone do not reach it. The browser
// tells its windows by _NET_WM_PID, and its unmapped helpers tell it too,
// so of the windows that answer, the largest wins: the one a page is in.
//
// It runs with xmu held.
func (x *xconn) findWindow(pid int) C.Window {
	var best C.Window
	var bestArea int
	var visit func(w C.Window)
	visit = func(w C.Window) {
		for _, child := range x.children(w) {
			visit(child)
		}
		if x.windowPID(w) != pid || !x.mapped(w) {
			return
		}
		rect, ok := x.geometry(w)
		if !ok {
			return
		}
		if area := rect.Dx() * rect.Dy(); area > bestArea {
			best, bestArea = w, area
		}
	}
	visit(C.XDefaultRootWindow(x.d))
	return best
}

// children copies the window IDs before XFree releases XQueryTree's
// array. Walking the tree recursively makes more Xlib calls.
//
// It runs with xmu held.
func (x *xconn) children(w C.Window) []C.Window {
	var root, parent C.Window
	var kids *C.Window
	var n C.uint
	if C.XQueryTree(x.d, w, &root, &parent, &kids, &n) == 0 || kids == nil {
		return nil
	}
	defer C.XFree(unsafe.Pointer(kids))
	return slices.Clone(unsafe.Slice(kids, int(n)))
}

// windowPID reads the process id a window tells of itself by _NET_WM_PID,
// or -1 where it tells of none.
//
// It runs with xmu held.
func (x *xconn) windowPID(w C.Window) int {
	if netWMPID == 0 {
		return -1
	}
	var type_ C.Atom
	var format C.int
	var n, left C.ulong
	var data *C.uchar
	if C.XGetWindowProperty(x.d, w, netWMPID, 0, 1, 0, C.XA_CARDINAL,
		&type_, &format, &n, &left, &data) != 0 || n == 0 || data == nil {
		return -1
	}
	defer C.XFree(unsafe.Pointer(data))
	return int(*(*C.long)(unsafe.Pointer(data)))
}

// mapped reports whether the window is shown, and drawn on the screen.
//
// It runs with xmu held.
func (x *xconn) mapped(w C.Window) bool {
	var attributes C.XWindowAttributes
	if C.XGetWindowAttributes(x.d, w, &attributes) == 0 {
		return false
	}
	return attributes.map_state == C.IsViewable
}

// geometry reads where the window is in its parent, which for an embedded
// site is the window it was taken into. ok is false where the window is
// gone, or is a window of no size.
//
// It runs with xmu held.
func (x *xconn) geometry(w C.Window) (rect image.Rectangle, ok bool) {
	var root C.Window
	var x_, y_ C.int
	var width, height, border, depth C.uint
	if C.XGetGeometry(x.d, w, &root, &x_, &y_, &width, &height, &border, &depth) == 0 {
		return image.Rectangle{}, false
	}
	if width == 0 || height == 0 {
		return image.Rectangle{}, false
	}
	return image.Rect(int(x_), int(y_), int(x_)+int(width), int(y_)+int(height)), true
}

// adopt takes the browser's window into the window of the application's
// own, over rect in that window's client area, and reports the wrapper it
// keeps it in. The browser's own window is wrapped in a window of the
// embedding's, placed where the panel has it; the browser's window sits at
// the wrapper's top left corner, the place the browser itself keeps its
// window at, which is what keeps it from setting the place back. Hidden
// and shown, it is the wrapper that goes: the browser's window never
// learns it was covered, and its page goes on as it was.
func (x *xconn) adopt(window C.Window, parent uintptr, rect image.Rectangle) (host C.Window, err error) {
	if parent == 0 {
		return 0, errors.New("no native window to host a site in")
	}
	xmu.Lock()
	defer xmu.Unlock()
	host = C.kg_create_host(x.d, C.Window(parent),
		C.int(rect.Min.X), C.int(rect.Min.Y),
		C.uint(max(rect.Dx(), 1)), C.uint(max(rect.Dy(), 1)))
	C.XUnmapWindow(x.d, window)
	C.XReparentWindow(x.d, window, host, 0, 0)
	C.XMoveResizeWindow(x.d, window,
		0, 0, C.uint(max(rect.Dx(), 1)), C.uint(max(rect.Dy(), 1)))
	C.XMapWindow(x.d, window)
	C.XMapWindow(x.d, host)
	C.XSync(x.d, 0)
	// The browser may set its window where it had it once more as it is
	// shown inside the wrapper: the corner is asked again until it holds.
	for range 20 {
		if at, ok := x.geometry(window); ok && at.Min == (image.Point{}) && at.Size() == rect.Size() {
			return host, nil
		}
		C.XMoveResizeWindow(x.d, window,
			0, 0, C.uint(max(rect.Dx(), 1)), C.uint(max(rect.Dy(), 1)))
		C.XSync(x.d, 0)
		time.Sleep(100 * time.Millisecond)
	}
	return 0, errors.New("the browser's window would not take its place")
}

// setBounds moves the wrapper of the embedded site's window over rect, in
// the client area of the window it was taken into, and the browser's window
// with it: the page fills the wrapper wherever the panel has it.
func (x *xconn) setBounds(host, window C.Window, rect image.Rectangle) {
	xmu.Lock()
	defer xmu.Unlock()
	C.XMoveResizeWindow(x.d, host,
		C.int(rect.Min.X), C.int(rect.Min.Y),
		C.uint(max(rect.Dx(), 1)), C.uint(max(rect.Dy(), 1)))
	C.XMoveResizeWindow(x.d, window,
		0, 0, C.uint(max(rect.Dx(), 1)), C.uint(max(rect.Dy(), 1)))
	C.XSync(x.d, 0)
}

// setVisible shows the embedded site's window, or hides it without closing
// its page: the wrapper goes, and the browser's window inside it — which
// never learns it was covered — draws on as it was, ready where it was.
func (x *xconn) setVisible(host C.Window, on bool) {
	xmu.Lock()
	defer xmu.Unlock()
	if on {
		C.XMapWindow(x.d, host)
	} else {
		C.XUnmapWindow(x.d, host)
	}
	C.XSync(x.d, 0)
}

// fit holds the browser's window to the wrapper it sits in, at the size
// the panel has the site: the browser sets its window to what the page
// prefers — an --app window sizes itself to its content, as the page
// settles — and does so again now and then, whatever the wrapper asks.
// The wrapper clips what would show beside the page, so the window is
// brought back as soon as it strays.
func (x *xconn) fit(host, window C.Window, rect image.Rectangle) {
	xmu.Lock()
	defer xmu.Unlock()
	var root C.Window
	var x_, y_ C.int
	var width, height, border, depth C.uint
	if C.XGetGeometry(x.d, window, &root, &x_, &y_, &width, &height, &border, &depth) == 0 {
		return
	}
	w, h := max(rect.Dx(), 1), max(rect.Dy(), 1)
	if int(x_) != 0 || int(y_) != 0 || int(width) != w || int(height) != h {
		C.XMoveResizeWindow(x.d, window, 0, 0, C.uint(w), C.uint(h))
		C.XSync(x.d, 0)
	}
}

// release hides the wrapper of the embedded site's window: the site goes
// from the window at once, whoever closes it waits for none of the
// browser's goodbyes.
func (x *xconn) release(host C.Window) {
	xmu.Lock()
	defer xmu.Unlock()
	C.XUnmapWindow(x.d, host)
	C.XSync(x.d, 0)
}

// destroy closes the wrapper of the embedded site's window, once the
// browser is gone: what the wrapper keeps is the browser's window, which
// goes with the browser, not with the site.
func (x *xconn) destroy(host C.Window) {
	xmu.Lock()
	defer xmu.Unlock()
	C.XDestroyWindow(x.d, host)
	C.XSync(x.d, 0)
}

// isChild reports whether the window was taken into the window parent, which
// the tests of the embedding ask of the browser's window.
func (x *xconn) isChild(window C.Window, parent uintptr) bool {
	xmu.Lock()
	defer xmu.Unlock()
	var root, of C.Window
	var kids *C.Window
	var n C.uint
	if C.XQueryTree(x.d, window, &root, &of, &kids, &n) == 0 {
		return false
	}
	if kids != nil {
		C.XFree(unsafe.Pointer(kids))
	}
	return uintptr(of) == parent
}

// createWindow opens a plain window of the connection's own, for the tests
// of the embedding to take a browser's window into: a window the client
// itself has is given it by the platform, not made here. destroyWindow
// closes it.
func (x *xconn) createWindow(width, height int) C.Window {
	xmu.Lock()
	defer xmu.Unlock()
	root := C.XDefaultRootWindow(x.d)
	window := C.XCreateSimpleWindow(x.d, root, 40, 40, C.uint(width), C.uint(height), 0, 0, 0)
	C.XMapWindow(x.d, window)
	C.XSync(x.d, 0)
	return window
}

// destroyWindow closes a window of createWindow's.
func (x *xconn) destroyWindow(window C.Window) {
	xmu.Lock()
	defer xmu.Unlock()
	C.XDestroyWindow(x.d, window)
	C.XSync(x.d, 0)
}

// embedProto is what the page of an embedded site is driven over, by the
// engine of the browser it is in: where the page is and what its history
// allows, moving in it, and who to tell of the page moving on its own.
type embedProto interface {
	state(ctx context.Context) (EmbedState, error)
	goBack(ctx context.Context) error
	goForward(ctx context.Context) error
	reload(ctx context.Context) error
	setEmbed(notify func(EmbedState))
}

// openEmbedded hosts the site in the user's own browser, its window
// reparented into the window parent over bounds. The browser is brought up
// on a goroutine of its own, which talks to the window's while it comes up:
// the window keeps handling events, and the site appears in the panel once
// the browser's window is taken into it. What is asked of the Embed before
// the browser is there is kept, and applied as soon as it is.
func openEmbedded(ctx context.Context, root, url string, parent uintptr, bounds image.Rectangle, onNavigated func(EmbedState)) (embedDriver, error) {
	chosen := findBrowser()
	if !chosen.found || (chosen.engine != engineChromium && chosen.engine != engineFirefox) || chosen.usable() != nil {
		return nil, fmt.Errorf("no Chromium-based browser or Firefox found to embed a site in")
	}
	if parent == 0 {
		return nil, errors.New("no native window to host a site in")
	}
	size := bounds.Size()
	if size.X <= 0 {
		size.X = 800
	}
	if size.Y <= 0 {
		size.Y = 600
	}
	if bounds == (image.Rectangle{}) {
		bounds = image.Rect(0, 0, size.X, size.Y)
	}
	e := &x11Embed{
		pageState: EmbedState{URL: url},
		notified:  onNavigated,
		bounds:    bounds,
		visible:   true,
	}
	go e.start(ctx, root, url, parent, size, chosen)
	return e, nil
}

// start brings the browser up and takes its window into the client's own,
// on a goroutine of openEmbedded's.
func (e *x11Embed) start(ctx context.Context, root, url string, parent uintptr, size image.Point, chosen browser) {
	// What the news feed opens keeps what the site keeps between
	// launches: its own persistent profile, apart from the Mini Apps',
	// and apart between the engines.
	if err := MoveSites(root); err != nil {
		log.Printf("miniapp: %v", err)
	}
	profile := Profile{Storage: Sites, Root: root, App: siteApp(chosen.engine)}
	page := Page{Width: size.X, Height: size.Y}
	if chosen.engine == engineFirefox {
		page.Env = []string{"GDK_BACKEND=x11"}
	} else {
		page.Args = []string{"--ozone-platform=x11"}
	}
	bridge, err := launch(ctx, url, profile, page, false)
	if err == nil {
		err = e.take(bridge, parent)
	}
	if err != nil {
		e.mu.Lock()
		e.failed, e.err = true, err
		e.mu.Unlock()
		e.closeDone()
		return
	}
}

// take adopts the browser the bridge launched: its window is looked for on
// the X server and reparented into the client's own.
func (e *x11Embed) take(bridge *Bridge, parent uintptr) error {
	conn, err := openXConn()
	if err != nil {
		bridge.Close()
		return err
	}
	e.mu.Lock()
	bounds := e.bounds
	e.bridge = bridge
	e.proto = bridge.proto.(embedProto)
	closed := e.closed
	e.mu.Unlock()
	if closed {
		bridge.Close()
		e.closeDone()
		return nil
	}
	// The browser tells of every page the site moves to, and what its
	// history then allows, on the protocol's own goroutines. The page it
	// opened with is not asked: a page still on its way is an entry with
	// no address, which would have the panel's address field show nothing.
	e.proto.setEmbed(func(state EmbedState) {
		e.mu.Lock()
		e.pageState = state
		notify := e.notified
		e.mu.Unlock()
		if notify != nil {
			notify(state)
		}
	})
	window, err := conn.windowOf(bridge.browser.Process.Pid, bridge.exited)
	if err == nil {
		var host C.Window
		host, err = conn.adopt(window, parent, bounds)
		if err == nil {
			e.mu.Lock()
			if e.closed {
				e.mu.Unlock()
				conn.release(host)
				bridge.Close()
				e.closeDone()
				return nil
			}
			e.window, e.host, e.conn = window, host, conn
			e.apply()
			e.mu.Unlock()
			e.closeDone()
			// The history is asked of the browser again and again
			// while the site is open: a navigation's history takes a
			// moment to hold what it will, and the page can tell of
			// no navigation at all, moving on its own.
			go e.watchEmbed(e.done())
			return nil
		}
	}
	if err != nil {
		bridge.Close()
		return err
	}
	return nil
}

// watchEmbed keeps the site's page state as it settles, and its window in
// the wrapper's hold: the events of a navigation tell of the page at once,
// but what the history then holds can lag behind the page it names, and a
// page can move without a navigation — and the browser can set its window
// to what the page prefers, beside the place the panel has it. The history
// is asked again and again until the site is gone, and what changed is
// told. It runs on a goroutine of its own, per embedded site.
func (e *x11Embed) watchEmbed(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case <-time.After(250 * time.Millisecond):
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		state, err := e.proto.state(ctx)
		cancel()
		if err != nil {
			// Busy, or between two pages: it is asked again. A browser
			// that is gone closes stop.
			continue
		}
		e.mu.Lock()
		bounds := e.bounds
		e.mu.Unlock()
		e.conn.fit(e.host, e.window, bounds)
		e.mu.Lock()
		if state != e.pageState {
			e.pageState = state
			notify := e.notified
			e.mu.Unlock()
			if notify != nil {
				notify(state)
			}
			continue
		}
		e.mu.Unlock()
	}
}

// x11Embed drives a site embedded in a window of the application's own:
// the page in the user's own Chromium-based browser, over the DevTools
// protocol, its window reparented into the client's.
type x11Embed struct {
	mu     sync.Mutex
	bridge *Bridge
	proto  embedProto
	// conn is the X server the browser's window was taken into the
	// client's own on; window that window, and host the wrapper of the
	// embedding's own that keeps it: placed where the panel has the site,
	// hidden and shown as the window's overlays would.
	conn   *xconn
	window C.Window
	host   C.Window
	err    error
	closed bool
	failed bool
	// notified is told of every page the site moves to, on a goroutine
	// of the protocol's own, and pageState is where it was last.
	notified  func(EmbedState)
	pageState EmbedState
	// doneOnce closes doneCh, once the browser is gone or its launch
	// has failed.
	doneOnce sync.Once
	doneCh   chan struct{}
	// url is the page to open once the browser is up, bounds its place
	// in the window's client area, and visible whether it is shown.
	url     string
	bounds  image.Rectangle
	visible bool
}

// apply tells the browser's window what was asked of the site while it came
// up, and what it is asked now: its place, which may have been asked while
// the window was on its way, its visibility, and its page. It runs on the
// goroutine of whoever calls it, with e.mu held.
func (e *x11Embed) apply() {
	if e.proto == nil || e.window == 0 || e.closed {
		return
	}
	e.conn.setBounds(e.host, e.window, e.bounds)
	if !e.visible {
		e.conn.setVisible(e.host, false)
	}
	if e.url != "" {
		url := e.url
		e.url = ""
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = e.bridge.Navigate(ctx, url)
		}()
	}
}

func (e *x11Embed) setBounds(rect image.Rectangle) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.bounds = rect
	if e.proto != nil && e.window != 0 && !e.closed {
		e.conn.setBounds(e.host, e.window, rect)
	}
}

func (e *x11Embed) setVisible(on bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.visible = on
	if e.proto != nil && e.window != 0 && !e.closed {
		e.conn.setVisible(e.host, on)
	}
}

func (e *x11Embed) navigate(url string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.proto == nil {
		if !e.failed && !e.closed {
			e.url = url
		}
		return
	}
	e.url = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = e.bridge.Navigate(ctx, url)
	}()
}

func (e *x11Embed) back() {
	e.mu.Lock()
	proto := e.proto
	e.mu.Unlock()
	if proto != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = proto.goBack(ctx)
		}()
	}
}

func (e *x11Embed) forward() {
	e.mu.Lock()
	proto := e.proto
	e.mu.Unlock()
	if proto != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = proto.goForward(ctx)
		}()
	}
}

func (e *x11Embed) reload() {
	e.mu.Lock()
	proto := e.proto
	e.mu.Unlock()
	if proto != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = proto.reload(ctx)
		}()
	}
}

func (e *x11Embed) state() EmbedState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pageState
}

// ready reports whether the site is shown: the browser is up and its window
// is taken into the client's own.
func (e *x11Embed) ready() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.proto != nil && e.window != 0
}

func (e *x11Embed) failure() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.err
}

// close ends the site: its window goes at once, and the browser with it,
// given every chance to put its storage away first — that takes seconds,
// and whoever closes an embedded site is the window's own frame, which
// waits for none of them. The wrapper is closed once the browser is gone:
// it keeps the browser's window, which goes with the browser.
func (e *x11Embed) close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	e.url = ""
	if e.window != 0 {
		e.conn.release(e.host)
	}
	if e.bridge != nil {
		bridge, host, conn := e.bridge, e.host, e.conn
		go func() {
			bridge.Close()
			<-bridge.exited
			if host != 0 {
				conn.destroy(host)
			}
		}()
	}
}

func (e *x11Embed) done() <-chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.doneCh == nil {
		e.doneCh = make(chan struct{})
	}
	return e.doneCh
}

// closeDone closes the Done channel once the browser is gone, or its launch
// has failed. It runs with e.mu held or on the goroutine that owns the
// driver's bring-up.
func (e *x11Embed) closeDone() {
	e.doneOnce.Do(func() {
		e.mu.Lock()
		if e.doneCh == nil {
			e.doneCh = make(chan struct{})
		}
		bridge := e.bridge
		e.mu.Unlock()
		if bridge == nil {
			close(e.doneCh)
			return
		}
		exited := bridge.exited
		// Once is already spent here, so the goroutine closes the
		// channel itself: a nested Do would run nothing.
		go func() {
			<-exited
			close(e.doneCh)
		}()
	})
}
