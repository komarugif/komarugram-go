// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/testenv"
	"komarugram/pkg/miniapp"
)

// fakeMethods answers what apps ask of Telegram.
type fakeMethods struct {
	mu            sync.Mutex
	asked         []string
	writes, menu  bool
	fail          error
	allowed, sent int
}

func (f *fakeMethods) InvokeWebAppMethod(_ context.Context, bot int64, method, params string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, itoa(bot)+" "+method+" "+params)
	switch method {
	case "refused":
		return "", model.WebAppError("KEY_INVALID")
	case "lost":
		return "", errors.New("dial tcp 10.0.0.1: no route")
	case "nonsense":
		return `{"a":`, nil
	}
	return `{"a":"1"}`, nil
}

func (f *fakeMethods) BotMayWrite(context.Context, int64) (bool, error) { return f.writes, nil }
func (f *fakeMethods) BotInMenu(context.Context, int64) (bool, error)   { return f.menu, nil }
func (f *fakeMethods) LetBotWrite(context.Context, int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.allowed++
	return f.fail
}
func (f *fakeMethods) SharePhone(context.Context, int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent++
	return f.fail
}

// newAsking opens an app at https://app.example whose questions the user
// answers with reply, nil for never.
func newAsking(t *testing.T, m *fakeMethods, reply func(*Question)) *harness {
	h := newHarness(t)
	h.app.homepage = "https://app.example"
	h.r.methods = m
	h.r.hooks.Ask = func(q *Question) {
		if reply != nil {
			reply(q)
		}
	}
	h.launch(model.WebViewInline)
	h.wait("the app to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.url != "" })
	return h
}

// answers waits for n answers to the page's frame.
func (h *harness) answers(n int) []string {
	h.t.Helper()
	get := func() []string { h.app.mu.Lock(); defer h.app.mu.Unlock(); return slices.Clone(h.app.sentTo) }
	h.wait("the answers", func() bool { return len(get()) >= n })
	return get()
}

// A method of Telegram's is called for the bot of the launch, and its answer
// goes to the page that asked, under the id it gave.
func TestCustomMethods(t *testing.T) {
	m := &fakeMethods{}
	h := newAsking(t, m, nil)
	ask := func(origin, data string) string {
		t.Helper()
		n := len(h.answers(0))
		h.app.emitFrom("f", origin, "web_app_invoke_custom_method", data)
		return h.answers(n + 1)[n]
	}
	for _, c := range []struct{ origin, data, want string }{
		{"https://app.example", `{"req_id":"r1","method":"getStorageValues","params":{"keys":["a"]}}`, `{"req_id":"r1","result":{"a":"1"}}`},
		{"https://app.example", `{"req_id":7,"method":"getStorageKeys"}`, `{"req_id":7,"result":{"a":"1"}}`},
		{"https://app.example", `{"req_id":"r2","method":"refused","params":{}}`, `{"error":"KEY_INVALID","req_id":"r2"}`},
		// The app is not told of the client's network.
		{"https://app.example", `{"req_id":"r3","method":"lost","params":{}}`, `{"error":"REQUEST_FAILED","req_id":"r3"}`},
		{"https://app.example", `{"req_id":"r4","method":"nonsense","params":{}}`, `{"error":"RESPONSE_INVALID","req_id":"r4"}`},
		// A frame of another site is not the bot's app.
		{"https://ads.example", `{"req_id":"r5","method":"getStorageValues","params":{}}`, `{"error":"METHOD_INVALID","req_id":"r5"}`},
	} {
		if got := ask(c.origin, c.data); !strings.HasSuffix(got, c.want) || !strings.Contains(got, c.origin) {
			t.Errorf("%s from %s is answered %q, want %q", c.data, c.origin, got, c.want)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if want := []string{`55 getStorageValues {"keys":["a"]}`, `55 getStorageKeys {}`, `55 refused {}`, `55 lost {}`, `55 nonsense {}`}; !slices.Equal(m.asked, want) {
		t.Errorf("Telegram was asked %q, want %q", m.asked, want)
	}
}

// The user is asked before the bot may write or gets the phone number, and the
// app is told what came of it.
func TestAccessAsksTheUser(t *testing.T) {
	yes := func(q *Question) { q.Reply(Reply{Text: "copied"}) }
	no := func(q *Question) { q.Reply(Reply{No: true}) }
	never := func(q *Question) { t.Errorf("asked the user %+v", q) }
	const own = "https://app.example"
	for _, c := range []struct {
		name          string
		m             *fakeMethods
		reply         func(*Question)
		origin, event string
		want          string
		allowed, sent int
	}{
		{"write", &fakeMethods{}, yes, own, "web_app_request_write_access", `{"status":"allowed"}`, 1, 0},
		{"write refused", &fakeMethods{}, no, own, "web_app_request_write_access", `{"status":"cancelled"}`, 0, 0},
		{"write already", &fakeMethods{writes: true}, never, own, "web_app_request_write_access", `{"status":"allowed"}`, 0, 0},
		{"write failed", &fakeMethods{fail: errors.New("no")}, yes, own, "web_app_request_write_access", `{"status":"cancelled"}`, 1, 0},
		{"phone", &fakeMethods{}, yes, own, "web_app_request_phone", `{"status":"sent"}`, 0, 1},
		{"phone refused", &fakeMethods{}, no, own, "web_app_request_phone", `{"status":"cancelled"}`, 0, 0},
		{"phone of another site", &fakeMethods{}, never, "https://ads.example", "web_app_request_phone", `{"status":"cancelled"}`, 0, 0},
		{"clipboard", &fakeMethods{menu: true}, yes, own, "web_app_read_text_from_clipboard", `{"data":"copied","req_id":"c"}`, 0, 0},
		{"clipboard refused", &fakeMethods{menu: true}, no, own, "web_app_read_text_from_clipboard", `{"data":null,"req_id":"c"}`, 0, 0},
		{"clipboard of a bot in no menu", &fakeMethods{}, never, own, "web_app_read_text_from_clipboard", `{"data":null,"req_id":"c"}`, 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := c.m
			h := newAsking(t, m, c.reply)
			h.app.emitFrom("f", c.origin, c.event, `{"req_id":"c"}`)
			if got := h.answers(1)[0]; !strings.HasSuffix(got, c.want) {
				t.Errorf("answered %q, want %q", got, c.want)
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.allowed != c.allowed || m.sent != c.sent {
				t.Errorf("let write %d times, sent the phone %d times; want %d and %d", m.allowed, m.sent, c.allowed, c.sent)
			}
		})
	}
}

// One question is asked at a time, and one left when the app closes is over.
func TestOneQuestionAtATime(t *testing.T) {
	asked := make(chan *Question, 2)
	h := newAsking(t, &fakeMethods{}, func(q *Question) { asked <- q })
	h.app.emitFrom("f", "https://app.example", "web_app_request_phone", "{}")
	h.app.emitFrom("f", "https://app.example", "web_app_request_phone", "{}")
	if got := h.answers(1); !strings.HasSuffix(got[0], `{"status":"cancelled"}`) || len(asked) != 1 {
		t.Fatalf("answered %q, with %d questions", got, len(asked))
	}
	h.app.Close()
	select {
	case <-(<-asked).Done():
	case <-time.After(3 * time.Second):
		t.Fatal("the question of an app that is gone is still asked")
	}
}

// Every script and answer works in a real browser, with Telegram's SDK and the
// demo's app, whose buttons are pressed.
func TestProtocolInBrowser(t *testing.T) {
	testenv.Integration(t, "starts a browser")
	if !miniapp.Available() {
		t.Skip("no browser to run Mini Apps in")
	}
	store := mockstore.New(time.Now(), 0)
	failed := make(chan error, 4)
	r := New(store, Hooks{
		Failed: func(err error) { failed <- err },
		Ask:    func(q *Question) { q.Reply(Reply{Text: "from the clipboard"}) },
	}, func() miniapp.Storage { return miniapp.Ephemeral }, "")
	t.Cleanup(r.Close)
	opened := make(chan App, 1)
	open := r.open
	r.open = func(ctx context.Context, u string, p miniapp.Params, prof miniapp.Profile, l Launch) (App, error) {
		app, err := open(ctx, u, p, prof, l)
		if err == nil {
			opened <- app
		}
		return app, err
	}
	r.Open(Launch{Request: model.WebViewRequest{Kind: model.WebViewSimple, Bot: mockstore.DemoWeatherBot}, Words: Words{Cancel: "Отмена"}},
		`{"bg_color":"#101417","text_color":"#ffffff","button_color":"#93cdf6","button_text_color":"#003350"}`)
	var app App
	select {
	case app = <-opened:
	case err := <-failed:
		t.Fatal(err)
	case <-time.After(time.Minute):
		t.Fatal("the app did not open")
	}
	eval := func(js string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		got, err := app.Eval(ctx, js)
		if err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		return got
	}
	wait := func(js, want string) {
		t.Helper()
		var got string
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if got = eval(js); strings.Contains(got, want) {
				return
			}
		}
		t.Fatalf("%s is %q, want %q in it", js, got, want)
	}
	const log = `String(document.getElementById('log')?.textContent)`
	press := func(id string) { eval(`document.getElementById('` + id + `').click(), ''`) }
	wait(log, "viewportChanged")

	press("cloud")
	wait(log, `cloud: read "", wrote 1`)
	press("cloud")
	wait(log, `cloud: read "1", wrote 2`)

	popup := `String(document.getElementById('__tg_popup')?.textContent)`
	press("popup")
	wait(popup, "Send 10 ⭐ for the forecast?PayNeverОтмена")
	eval(`[...document.querySelectorAll('#__tg_popup button')].find(b => b.textContent === 'Pay').click(), ''`)
	wait(log, `popup → "pay"`)
	press("popup")
	wait(popup, "Never")
	eval(`document.getElementById('__tg_popup').dispatchEvent(new Event('cancel', {cancelable: true})), ''`)
	wait(log, "popup → null")
	wait(popup, "undefined")

	press("write")
	wait(log, "write access → true")
	press("phone")
	wait(log, "phone → true 79001234567")
	press("clipboard")
	wait(log, `clipboard → "from the clipboard"`)

	press("show-mainbutton")
	press("show-secondarybutton")
	wait(`[...document.querySelectorAll('#__tg_buttons button')].filter(b => b.style.display !== 'none').map(b => b.textContent).join()`, "Cancel,Pay 10 ⭐")
	eval(`document.querySelector('#__tg_buttons [data-name=secondary]').click(), ''`)
	wait(log, "secondaryButtonClicked")
	press("colors")
	wait(`document.querySelector('meta[name="theme-color"]')?.content + getComputedStyle(document.getElementById('__tg_buttons')).backgroundColor`, "#2e7d32rgb(46, 125, 50)")
	// Without a touch of the page the browser may refuse, which is told too.
	press("fullscreen")
	wait(log, "fullscreen")
	select {
	case err := <-failed:
		t.Error(err)
	default:
	}
}
