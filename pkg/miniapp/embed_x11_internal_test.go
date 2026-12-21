// SPDX-License-Identifier: Unlicense OR MIT

//go:build ((linux && !android) || freebsd || openbsd) && !nox11 && cgo

package miniapp

import (
	"context"
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"komarugram/internal/testenv"
)

// The tests here host a page of the test's own in the user's browser,
// embedded in a window the test opens, the way the news feed's site panel
// does. They skip without an X display or a browser to embed in, and in
// -short: they start a browser and open a window of their own on the
// screen, for the time they run.

// embedWaitFor waits until what holds, or fails the test saying what it
// waited for.
func embedWaitFor(t *testing.T, within time.Duration, what string, holds func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if holds() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// embedPageLoaded reports whether the embedded site's page is the one at
// url and has finished loading. A navigation asked of a page still on its
// way replaces the entry it is on: the history would have nothing behind
// it, so a page is always let load before it is navigated.
func embedPageLoaded(e *x11Embed, url string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	at, err := e.bridge.Eval(ctx, "document.readyState + \" \" + location.href")
	e.mu.Lock()
	onIt := e.pageState.URL == url
	e.mu.Unlock()
	return err == nil && at == "complete "+url && onIt
}

// TestEmbedX11 drives the embedded site the way the panel of the news
// feed does, in the first browser found of each engine that can host one:
// the browser's window is taken into a window of the test's own and
// placed where the panel has it, hidden and shown again as the window's
// overlays would, and its page is driven over the browser's protocol —
// the address it is on, what its history allows, back, forward and
// reload.
func TestEmbedX11(t *testing.T) {
	testenv.Integration(t, "starts a browser")
	if os.Getenv("DISPLAY") == "" {
		t.Skip("no X display")
	}
	conn, err := openXConn()
	if err != nil {
		t.Skipf("no X server to embed a site in: %v", err)
	}
	var engines []browser
	for _, found := range candidates() {
		if !found.found || found.usable() != nil {
			continue
		}
		switch found.engine {
		case engineChromium, engineFirefox:
		default:
			continue
		}
		if len(engines) > 0 && engines[len(engines)-1].engine == found.engine {
			continue
		}
		engines = append(engines, found)
	}
	if len(engines) == 0 {
		t.Skip("no Chromium-based browser or Firefox found")
	}
	for _, chosen := range engines {
		t.Run(filepath.Base(chosen.ref), func(t *testing.T) {
			useBrowser(t, chosen)
			// The panel keeps its sites in the cache directory: one of
			// the test's own, not the user's.
			cache := t.TempDir()
			t.Setenv("XDG_CACHE_HOME", cache)
			root, err := Profile{}.root()
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(root, cache) {
				t.Fatal("the test would open the user's own profile", root)
			}
			removeSnapRoots(t, root)
			testEmbedX11(t, conn)
		})
	}
}

// testEmbedX11 is one browser's run of TestEmbedX11.
func testEmbedX11(t *testing.T, conn *xconn) {
	parent := conn.createWindow(900, 700)
	defer conn.destroyWindow(parent)

	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "<title>%s</title><h1>%s</h1>", r.URL.Path, r.URL.Path)
	}))
	defer site.Close()

	bounds := image.Rect(20, 10, 720, 510)
	embed, err := OpenEmbedded(context.Background(), site.URL+"/one", uintptr(parent), bounds, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer embed.Close()
	driver := embed.driver.(*x11Embed)

	// The browser's window comes up and is taken into the test's own,
	// over the bounds the panel gave it. A browser starts slower than
	// another, the first of a cold machine slower again.
	embedWaitFor(t, 2*time.Minute, "the browser's window", func() bool {
		return embed.Ready() || embed.Err() != nil
	})
	if err := embed.Err(); err != nil {
		if strings.Contains(err.Error(), "already open in another window") {
			// Another window holds the embedded site's profile, as the
			// panel of another client does: nothing here can be tested.
			t.Skipf("the site panel is open in another window: %v", err)
		}
		t.Fatalf("the site never came up: %v", err)
	}
	if !conn.isChild(driver.host, uintptr(parent)) {
		t.Error("the site's wrapper was not taken into the test's")
	}
	if !conn.isChild(driver.window, uintptr(driver.host)) {
		t.Error("the browser's window was not taken into the wrapper")
	}
	xmu.Lock()
	at, ok := conn.geometry(driver.host)
	shown := ok && conn.mapped(driver.host)
	xmu.Unlock()
	if !ok || at != bounds {
		t.Errorf("the site's wrapper is at %v, want %v", at, bounds)
	}
	if !shown {
		t.Error("the site's wrapper was not shown")
	}

	// The first page, let to load before it is navigated, with the
	// history's ends behind it: nothing to go back or forward to.
	embedWaitFor(t, 30*time.Second, "the first page to load", func() bool {
		state := embed.State()
		return embedPageLoaded(driver, site.URL+"/one") &&
			state.URL == site.URL+"/one" && !state.CanBack && !state.CanForward
	})

	// A link the panel follows: the address moves, and there is a page
	// to go back to — and still nothing forward.
	embed.Navigate(site.URL + "/two")
	embedWaitFor(t, 30*time.Second, "the second page", func() bool {
		state := embed.State()
		return state.URL == site.URL+"/two" && state.CanBack && !state.CanForward
	})

	// Back, forward and reload, as the panel's controls ask them.
	embed.Back()
	embedWaitFor(t, 30*time.Second, "going back", func() bool {
		state := embed.State()
		return state.URL == site.URL+"/one" && !state.CanBack && state.CanForward
	})
	embed.Forward()
	embedWaitFor(t, 30*time.Second, "going forward", func() bool {
		state := embed.State()
		return state.URL == site.URL+"/two" && state.CanBack && !state.CanForward
	})
	embed.Reload()
	embedWaitFor(t, 30*time.Second, "the reload to settle", func() bool {
		return embed.State().URL == site.URL+"/two"
	})

	// Hidden as an overlay of the window would, and shown again: the
	// browser's page goes nowhere.
	embed.SetVisible(false)
	xmu.Lock()
	_, ok = conn.geometry(driver.host)
	shown = ok && conn.mapped(driver.host)
	xmu.Unlock()
	if shown {
		t.Error("the site's wrapper was shown while the site was hidden")
	}
	embed.SetVisible(true)
	xmu.Lock()
	_, ok = conn.geometry(driver.host)
	shown = ok && conn.mapped(driver.host)
	xmu.Unlock()
	if !shown {
		t.Error("the site's wrapper stayed hidden once the site was shown again")
	}

	// The window is placed again, as the panel's place changes.
	moved := image.Rect(10, 40, 640, 530)
	embed.SetBounds(moved)
	xmu.Lock()
	at, ok = conn.geometry(driver.host)
	xmu.Unlock()
	if !ok || at != moved {
		t.Errorf("the site's wrapper is at %v after SetBounds, want %v", at, moved)
	}

	// Closed, the site goes: its window and the browser with it.
	embed.Close()
	select {
	case <-embed.Done():
	case <-time.After(30 * time.Second):
		t.Fatal("the browser did not go with the site")
	}
	embedWaitFor(t, 30*time.Second, "the site's window to go", func() bool {
		xmu.Lock()
		defer xmu.Unlock()
		_, ok := conn.geometry(driver.host)
		return !ok
	})
}
