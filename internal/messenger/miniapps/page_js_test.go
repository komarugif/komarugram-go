// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"strings"
	"syscall/js"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/miniapp"
)

// Run in test.html, beside the files of the demo's Mini App.
func TestAppInPage(t *testing.T) {
	doc := js.Global().Get("document")
	if !doc.Truthy() || !js.Global().Get("komarugramMiniApps").Truthy() {
		t.Skip("needs the browser test page")
	}
	demo, err := miniapp.ServeDemo()
	if err != nil {
		t.Fatal(err)
	}
	until := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("waited for " + what)
			}
		}
	}
	find := func(css string) js.Value { return doc.Call("querySelector", css) }
	failed := make(chan error, 1)
	r := New(new(fakeStore), Hooks{Failed: func(err error) { failed <- err }}, func() miniapp.Storage { return miniapp.Shared }, "")
	defer r.Close()

	// Another window of the page is there first, as the client's own is.
	doc.Call("getElementById", "giowindow").Call("gioCreateWindow")
	params := demo.Params
	params.ThemeParams = ""
	app, err := openInPage(demo.URL, params, Launch{Request: model.WebViewRequest{Theme: `{"bg_color":"#102030"}`}, Title: "Weather", Words: Words{Cancel: "No"}})
	if err != nil {
		t.Fatal(err)
	}
	r.track(app, &run{r: r, ctx: r.ctx, cancel: func() {}, app: app, theme: `{"bg_color":"#102030"}`})
	frame := find(".gio-frame iframe")
	if strings.Contains(frame.Call("getAttribute", "sandbox").String(), "allow-same-origin") {
		t.Fatal("a page of the client's own origin has that origin in the frame")
	}
	until("the app to speak", func() bool { return len(app.Events()) > 0 })
	until("its back button", func() bool { return !find(".gio-frame .gio-back").Get("hidden").Bool() })
	if got := find(".gio-frame .gio-caption").Get("textContent").String(); got != "Weather" {
		t.Fatalf("the window is named %q", got)
	}

	// say posts what the app's page would: the test cannot click in it.
	say := func(message string) {
		// Firefox makes no MessageEvent of another site's window.
		e := js.Global().Get("Event").New("message")
		e.Set("data", message)
		e.Set("origin", "null")
		e.Set("source", frame.Get("contentWindow"))
		js.Global().Call("dispatchEvent", e)
	}
	say(`{"eventType":"web_app_setup_main_button","eventData":{"is_visible":true,"text":"Pay"}}`)
	if b := find(".gio-frame .mini-buttons"); b.Get("hidden").Bool() || b.Get("textContent").String() != "Pay" {
		t.Fatal("the app's button is not shown")
	}
	say(`{"eventType":"web_app_setup_main_button","eventData":{"is_visible":false,"text":"Pay"}}`)
	if !find(".gio-frame .mini-buttons").Get("hidden").Bool() {
		t.Fatal("the app's button is still shown")
	}
	say(`{"eventType":"web_app_open_popup","eventData":{"title":"T","message":"Pay?","buttons":[{"id":"a","type":"default","text":"Yes"},{"type":"cancel"}]}}`)
	if p := find(".gio-frame .mini-popup"); !p.Truthy() || p.Get("textContent").String() != "TPay?YesNo" {
		t.Fatal("the app's popup is not shown")
	}
	find(".gio-frame .mini-popup button").Call("click")
	if find(".gio-frame .mini-popup").Truthy() || !find(".gio-frame .mini-shade").Get("hidden").Bool() {
		t.Fatal("the app's popup stays after its answer")
	}
	// The client answers a link of Telegram's in its own window, which the
	// app's gets out of the way of.
	before := len(app.Events())
	say(`{"eventType":"web_app_open_tg_link","eventData":{"path_full":"/telegram"}}`)
	if e := app.Events(); len(e) != before+1 || e[before].Type != "web_app_open_tg_link" || e[before].Data != `{"path_full":"/telegram"}` {
		t.Fatalf("the client was told %+v", e[before:])
	}
	if !find(".gio-frame.folded iframe").Truthy() {
		t.Fatal("the app's window covers the client's answer")
	}

	// Only the app's page is heard, not another that posts the same.
	js.Global().Call("postMessage", `{"eventType":"web_app_close"}`, "*")
	time.Sleep(300 * time.Millisecond)
	if !app.Running() {
		t.Fatal("a message of another page closed the app")
	}

	find(".gio-frame .gio-close").Call("click")
	until("the runner to let go", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.running) == 0
	})

	for _, address := range []string{"javascript:alert(1)", "http://example.com/", "data:text/html,a", "nonsense:"} {
		if _, err := openInPage(address, miniapp.Params{}, Launch{}); err == nil {
			t.Fatalf("opened %s", address)
		}
	}
	if find(".gio-frame iframe").Truthy() {
		t.Fatal("a refused address left a window")
	}
}
