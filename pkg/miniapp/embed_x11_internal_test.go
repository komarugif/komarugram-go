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
	"strings"
	"testing"
	"time"

	"komarugram/internal/testenv"
)

// The tests here host a page of the test's own in the user's browser,
// embedded in a window the test opens, the way the news feed's site panel
// does. They skip without an X display or a Chromium-based browser, and in
// -short: they start a browser and open a window of their own on the
// screen, for the time they run.

// embedWaitFor waits until what holds, or fails the test saying what it
// waited for.
func embedWaitFor(t *testing.T, what string, holds func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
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
	return err == nil && at == "complete "+url && e.pageState.URL == url
}

// TestEmbedX11 drives the embedded site the way the panel of the news
// feed does: the browser's window is taken into a window of the test's own
// and placed where the panel has it, hidden and shown again as the window's
// overlays would, and its page is driven over the DevTools protocol — the
// address it is on, what its history allows, back, forward and reload.
func TestEmbedX11(t *testing.T) {
	testenv.Integration(t, "starts a browser")
	if os.Getenv("DISPLAY") == "" {
		t.Skip("no X display")
	}
	if found := findBrowser(); !found.found || found.engine != engineChromium {
		t.Skip("no Chromium-based browser found")
	}
	conn, err := openXConn()
	if err != nil {
		t.Skipf("no X server to embed a site in: %v", err)
	}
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
	// over the bounds the panel gave it.
	embedWaitFor(t, "the browser's window", func() bool {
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

	// The first page, let to load before it is navigated.
	embedWaitFor(t, "the first page to load", func() bool {
		return embedPageLoaded(driver, site.URL+"/one")
	})

	// A link the panel follows: the address moves, and there is a page
	// to go back to.
	embed.Navigate(site.URL + "/two")
	embedWaitFor(t, "the second page", func() bool {
		state := embed.State()
		return state.URL == site.URL+"/two" && state.CanBack
	})

	// Back, forward and reload, as the panel's controls ask them.
	embed.Back()
	embedWaitFor(t, "going back", func() bool {
		state := embed.State()
		return state.URL == site.URL+"/one" && state.CanForward
	})
	embed.Forward()
	embedWaitFor(t, "going forward", func() bool {
		state := embed.State()
		return state.URL == site.URL+"/two" && state.CanBack
	})
	embed.Reload()
	embedWaitFor(t, "the reload to settle", func() bool {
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
	case <-time.After(20 * time.Second):
		t.Fatal("the browser did not go with the site")
	}
	embedWaitFor(t, "the site's window to go", func() bool {
		xmu.Lock()
		defer xmu.Unlock()
		_, ok := conn.geometry(driver.host)
		return !ok
	})
}
