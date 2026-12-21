// SPDX-License-Identifier: Unlicense OR MIT

//go:build windows

package miniapp

import (
	"context"
	"fmt"
	"image"
	"log"
	"sync"
	"time"
)

const embeddedOK = true

// embeddedRuntime reports whether an Edge WebView2 runtime was found,
// once the browser search has run. The runtime is one of the browsers the
// search finds, ranked before the rest.
func embeddedRuntime() (ok, known bool) {
	if !browserSearched.Load() {
		return false, false
	}
	return browserFound.engine == engineWebView2 && browserFound.usable() == nil, true
}

func embeddedRuntimeSearch() {
	if browserSearched.Load() {
		return
	}
	go findBrowser()
}

// openEmbedded hosts the site in a child window of parent, as an Edge
// WebView2 controller bound to that child. The WebView2 runtime runs the
// page in-process, on a thread of its own that talks to the window's: the
// window's thread must keep handling events while the webview comes up, so
// the launch is left to a goroutine and what the Embed is asked meanwhile
// is applied once the webview is there.
func openEmbedded(ctx context.Context, root, url string, parent uintptr, bounds image.Rectangle, onNavigated func(EmbedState)) (embedDriver, error) {
	chosen := findBrowser()
	if !chosen.found || chosen.engine != engineWebView2 || chosen.usable() != nil {
		return nil, fmt.Errorf("no Edge WebView2 runtime found")
	}
	// What the news feed opens keeps what the site keeps between launches:
	// its own persistent profile, apart from the Mini Apps'.
	profile := Profile{Storage: Sites, Root: root, App: siteApp(chosen.engine)}
	size := bounds.Size()
	if size.X <= 0 {
		size.X = 1
	}
	if size.Y <= 0 {
		size.Y = 1
	}
	e := &wv2Embed{
		pageState: EmbedState{URL: url},
		notified:  onNavigated,
	}
	go func() {
		if err := MoveSites(root); err != nil {
			log.Printf("miniapp: %v", err)
		}
		dir, ephemeral, release, err := profile.acquire("")
		var bridge *Bridge
		if err == nil {
			if bridge, err = launchWebView2(ctx, chosen, url, dir, ephemeral, Page{Width: size.X, Height: size.Y}, false, parent); err != nil {
				release()
			}
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if err != nil {
			e.failed = true
			e.err = err
			e.closeDone()
			return
		}
		bridge.releaseProfile = release
		e.bridge = bridge
		// Closed before it came up: it goes as soon as it is here.
		if e.closed {
			go bridge.Close()
			e.closeDone()
			return
		}
		e.proto = bridge.proto.(*wv2Proto)
		// The webview tells of every page it moves to, and of what its
		// history then allows, on its own thread.
		e.proto.embed = func(source string, canBack, canForward bool) {
			e.mu.Lock()
			e.pageState = EmbedState{URL: source, CanBack: canBack, CanForward: canForward}
			notify := e.notified
			e.mu.Unlock()
			if notify != nil {
				notify(e.pageState)
			}
		}
		e.closeDone()
		e.apply()
		// The page the webview opened first may have been told of before
		// the embed was listening: its address is asked of the view now.
		e.proto.post(e.proto.notifyEmbed)
	}()
	return e, nil
}

// wv2Embed drives the webview of one site embedded in a window of the
// application's own. What is asked of it before the webview is up is kept,
// and applied as soon as it is.
type wv2Embed struct {
	mu     sync.Mutex
	bridge *Bridge
	proto  *wv2Proto
	err    error
	closed bool
	failed bool
	// notified is told of every page the webview moves to, on the webview's
	// own thread, and state is where its page was last.
	notified  func(EmbedState)
	pageState EmbedState
	// doneOnce closes done: with the webview gone, or with its launch
	// failed.
	doneOnce sync.Once
	doneCh   chan struct{}
	// url is the page to open once the webview is up, bounds its place and
	// haveBounds whether it has one, and visible whether it is shown.
	url        string
	bounds     image.Rectangle
	haveBounds bool
	visible    bool
}

func (e *wv2Embed) closeDone() {
	e.doneOnce.Do(func() {
		if e.doneCh == nil {
			e.doneCh = make(chan struct{})
		}
		if e.bridge == nil {
			close(e.doneCh)
			return
		}
		exited := e.bridge.exited
		// Once is already spent here, so the goroutine closes the channel
		// itself: a nested Do would run nothing.
		go func() {
			<-exited
			close(e.doneCh)
		}()
	})
}

// apply tells the webview what was asked of it while it came up, and what
// it is asked now: its place, its visibility and its page. It runs on the
// thread of whoever calls it and on the launch's, with e.mu held.
func (e *wv2Embed) apply() {
	if e.proto == nil || e.closed {
		return
	}
	if e.haveBounds {
		e.proto.setEmbedBounds(int32(e.bounds.Min.X), int32(e.bounds.Min.Y), int32(max(e.bounds.Dx(), 1)), int32(max(e.bounds.Dy(), 1)))
	}
	if !e.visible {
		e.proto.setEmbedVisible(false)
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

func (e *wv2Embed) setBounds(rect image.Rectangle) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.bounds, e.haveBounds = rect, true
	if e.proto != nil {
		e.proto.setEmbedBounds(int32(rect.Min.X), int32(rect.Min.Y), int32(max(rect.Dx(), 1)), int32(max(rect.Dy(), 1)))
	}
}

func (e *wv2Embed) setVisible(on bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.visible = on
	if e.proto != nil {
		e.proto.setEmbedVisible(on)
	}
}

func (e *wv2Embed) navigate(url string) {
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

func (e *wv2Embed) back() {
	e.mu.Lock()
	proto := e.proto
	e.mu.Unlock()
	if proto != nil {
		proto.goBack()
	}
}

func (e *wv2Embed) forward() {
	e.mu.Lock()
	proto := e.proto
	e.mu.Unlock()
	if proto != nil {
		proto.goForward()
	}
}

func (e *wv2Embed) reload() {
	e.mu.Lock()
	proto := e.proto
	e.mu.Unlock()
	if proto != nil {
		proto.reload()
	}
}

func (e *wv2Embed) state() EmbedState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pageState
}

func (e *wv2Embed) ready() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.proto != nil
}

func (e *wv2Embed) failure() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.err
}

func (e *wv2Embed) close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	e.url = ""
	if e.bridge != nil {
		// The browser is given every chance to put its storage away, and
		// that takes seconds; whoever closes an embedded webview is the
		// window's own frame, and waits for none of them.
		bridge := e.bridge
		go bridge.Close()
	}
}

func (e *wv2Embed) done() <-chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.doneCh == nil {
		e.doneCh = make(chan struct{})
	}
	return e.doneCh
}
