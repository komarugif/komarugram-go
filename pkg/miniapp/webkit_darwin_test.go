// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && cgo

package miniapp

import (
	"context"
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/testenv"
)

// The real SDK tests also run against WebKit when requested. As in the
// messenger, AppKit owns the main thread while Go drives the windows.
func init() {
	if os.Getenv("KOMARUGRAM_TEST_WEBKIT") != "" {
		runWithAppKit = func(m *testing.M) {
			EnableWebKit()
			go func() {
				defer crash.Recover("WebKit tests", func(*crash.Panic) { os.Exit(1) })
				os.Exit(testenv.RunInTempDir(m))
			}()
			app.Main()
		}
	}
}

func TestWebKitPanel(t *testing.T) {
	testenv.Integration(t, "opens a Gio window and a WebKit view")
	if runWithAppKit == nil {
		t.Skip("set KOMARUGRAM_TEST_WEBKIT=1")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><body style="background:#3065ac;color:white">News panel<script>
  function check() {
    if (typeof TelegramWebviewProxy === 'undefined' && !document.hidden &&
        innerWidth > 1 && innerHeight > 1 && !location.hash) location.replace('#loaded');
  }
  addEventListener('resize', check);
  document.addEventListener('visibilitychange', check);
  check();
  </script>`)
	}))
	defer server.Close()
	win := new(app.Window)
	win.Option(app.Title("WebKit panel test"))
	var ops op.Ops
	var host *Embed
	var stage int
	deadline := time.AfterFunc(20*time.Second, func() { win.Perform(system.ActionClose) })
	defer deadline.Stop()
	for {
		switch ev := win.Event().(type) {
		case app.AppKitViewEvent:
			if ev.View == 0 || host != nil {
				continue
			}
			var err error
			host, err = OpenEmbedded(context.Background(), t.TempDir(), server.URL+"/one", ev.View, image.Rectangle{}, func(EmbedState) { win.Invalidate() })
			if err != nil {
				t.Fatal(err)
			}
			defer host.Close()
			host.SetBounds(image.Rect(40, 80, 600, 540))
			host.SetVisible(true)
		case app.FrameEvent:
			ev.Frame(&ops)
			if host == nil {
				continue
			}
			if err := host.Err(); err != nil {
				t.Fatal(err)
			}
			page := host.State()
			switch {
			case stage == 0 && page.URL == server.URL+"/one#loaded":
				host.SetVisible(false)
				host.SetBounds(image.Rect(80, 100, 650, 560))
				host.SetVisible(true)
				host.Navigate(server.URL + "/two")
				stage++
			case stage == 1 && page.URL == server.URL+"/two#loaded" && page.CanBack:
				host.Back()
				stage++
			case stage == 2 && page.URL == server.URL+"/one#loaded" && page.CanForward:
				host.Forward()
				stage++
			case stage == 3 && page.URL == server.URL+"/two#loaded":
				host.Close()
				stage++
				win.Perform(system.ActionClose)
			}
		case app.DestroyEvent:
			if stage != 4 {
				t.Fatalf("window closed at stage %d: %v", stage, ev.Err)
			}
			select {
			case <-host.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("webview not released")
			}
			return
		}
	}
}

// An OAuth widget may be in a different origin from its host. The reply
// belongs to that frame and must not reach a replacement document.
func TestWebKitFrameReply(t *testing.T) {
	testenv.Integration(t, "opens a WebKit Mini App")
	if runWithAppKit == nil || findBrowser().engine != engineWebKit {
		t.Skip("requires WebKit")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	widget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><script>
  window.Telegram = {WebView:{receiveEvent: (type, data) => parent.postMessage(data, '*')}};
  TelegramWebviewProxy.postEvent("widget", "{}");
  </script>`)
	}))
	defer widget.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<!doctype html><script>window.onmessage = e => document.title = e.data;
  window.open("https://example.org/");</script><iframe src="%s"></iframe>`, widget.URL)
	}))
	defer site.Close()
	b, err := OpenSite(ctx, site.URL, Profile{}, Page{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	wait := func(check func() bool) {
		t.Helper()
		for !check() {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(25 * time.Millisecond):
			}
		}
	}
	wait(func() bool { return len(b.Events()) > 0 && len(b.WindowAsks()) > 0 })
	event := b.Events()[0]
	if b.PageOrigin() != site.URL || event.Origin != widget.URL || b.WindowAsks()[0] != "https://example.org/" {
		t.Fatalf("page %q, event %+v, window %q", b.PageOrigin(), event, b.WindowAsks())
	}
	if err := b.SendTo(ctx, event.Frame, site.URL, "reply", `"wrong"`); err == nil {
		t.Fatal("accepted the wrong origin")
	}
	if err := b.SendTo(ctx, event.Frame, event.Origin, "reply", `"received"`); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { title, _ := b.Eval(ctx, "document.title"); return title == "received" })
	if err := b.Navigate(ctx, site.URL+"/next"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return len(b.Events()) > 1 })
	if err := b.SendTo(ctx, event.Frame, event.Origin, "reply", `"late"`); err == nil {
		t.Fatal("accepted a stale frame")
	}
}
