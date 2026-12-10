// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// popupEndpoint answers every command with success, in the dialect of bidi
// when it is, and tells what commands it got, with their parameters.
func popupEndpoint(t *testing.T, bidi bool) (url string, got func() []string) {
	t.Helper()
	var mu sync.Mutex
	var commands []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var request struct {
				ID     int             `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if json.Unmarshal(data, &request) != nil {
				return
			}
			mu.Lock()
			commands = append(commands, request.Method+" "+string(request.Params))
			mu.Unlock()
			reply := map[string]any{"id": request.ID, "result": map[string]any{}}
			if bidi {
				reply["type"] = "success"
			}
			payload, _ := json.Marshal(reply)
			_ = conn.Write(r.Context(), websocket.MessageText, payload)
		}
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http"), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), commands...)
	}
}

// poll waits for what the test needs of the browser's answers, which a
// goroutine of the handler sends.
func poll(t *testing.T, what func() bool, whatFor string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if what() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", whatFor)
}

// A popup the page asked to have opened is asked of the client by its URL
// and closed; a window of nobody the page knows is not, and neither is one
// asked of twice.
func TestCDPPopupAsk(t *testing.T) {
	url, got := popupEndpoint(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	b := &Bridge{}
	rpc, err := dialRPC(ctx, url, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { rpc.read(ctx); close(done) }()
	defer func() { rpc.close(); <-done }()
	p := &cdp{
		bridge: b, rpc: rpc, own: "own-target",
		frames:   map[string]string{"frame-1": "https://fragment.com/"},
		contexts: map[string]cdpContext{}, popups: map[string]bool{},
	}

	// The popup is told of before it tells where it goes.
	p.event("", "Target.targetCreated", json.RawMessage(`{"targetInfo":{"targetId":"pop","type":"page","url":"","openerId":"own-target"}}`))
	if asks := b.WindowAsks(); len(asks) != 0 {
		t.Errorf("asked of a popup with no URL yet: %v", asks)
	}

	// A frame of the page may ask for one too, and a window of another
	// page is not the client's to be asked of.
	p.event("", "Target.targetInfoChanged", json.RawMessage(`{"targetInfo":{"targetId":"pop","type":"page","url":"https://t.me/sendgrams?startapp=tonconnect-v__2","openerId":"own-target"}}`))
	p.event("", "Target.targetInfoChanged", json.RawMessage(`{"targetInfo":{"targetId":"frame-pop","type":"page","url":"https://example.org/frame-pop","openerId":"frame-target","openerFrameId":"frame-1"}}`))
	p.event("", "Target.targetInfoChanged", json.RawMessage(`{"targetInfo":{"targetId":"stranger","type":"page","url":"https://example.org/stranger","openerId":"another-target"}}`))

	// Telling of the same popup again asks of it no more.
	p.event("", "Target.targetInfoChanged", json.RawMessage(`{"targetInfo":{"targetId":"pop","type":"page","url":"https://t.me/sendgrams?startapp=tonconnect-v__2","openerId":"own-target"}}`))

	poll(t, func() bool { return len(b.WindowAsks()) == 2 }, "the popups to be asked of")
	if asks := b.WindowAsks(); asks[0] != "https://t.me/sendgrams?startapp=tonconnect-v__2" ||
		asks[1] != "https://example.org/frame-pop" {
		t.Errorf("asked to open %v", asks)
	}
	poll(t, func() bool { return len(got()) == 2 }, "the popups to be closed")
	for _, closed := range got() {
		if !strings.Contains(closed, "Target.closeTarget") {
			t.Errorf("sent %s", closed)
		}
	}
	if !strings.Contains(strings.Join(got(), " "), `"pop"`) ||
		!strings.Contains(strings.Join(got(), " "), `"frame-pop"`) {
		t.Errorf("closed %v", got())
	}
}

// The window the page asked to have opened is asked of the client by the
// URL it starts on and closed; a frame of the page and a tab of the
// browser's own are not.
func TestBiDiPopupAsk(t *testing.T) {
	url, got := popupEndpoint(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	b := &Bridge{}
	rpc, err := dialRPC(ctx, url, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { rpc.read(ctx); close(done) }()
	defer func() { rpc.close(); <-done }()
	p := &bidi{
		bridge: b, rpc: rpc, context: "main-context",
		contexts: map[string]string{}, popups: map[string]bool{},
	}

	// A frame of the page, the popup before it tells where it goes, and a
	// tab of the browser's own.
	p.event("", "browsingContext.contextCreated", json.RawMessage(`{"context":"frame","parent":"main-context","url":"https://oauth.telegram.org/"}`))
	p.event("", "browsingContext.contextCreated", json.RawMessage(`{"context":"pop","parent":null,"originalOpener":"main-context","url":"about:blank"}`))
	p.event("", "browsingContext.contextCreated", json.RawMessage(`{"context":"tab","parent":null,"originalOpener":null,"url":"about:newtab"}`))
	if asks := b.WindowAsks(); len(asks) != 0 {
		t.Errorf("asked of a popup with no URL yet: %v", asks)
	}

	// The popup tells where it goes: asked of, and closed. What it tells
	// after that is no longer asked of.
	p.event("", "browsingContext.navigationStarted", json.RawMessage(`{"context":"pop","url":"https://t.me/sendgrams?startapp=tonconnect-v__2"}`))
	p.event("", "browsingContext.domContentLoaded", json.RawMessage(`{"context":"pop","url":"https://t.me/sendgrams?startapp=tonconnect-v__2"}`))

	poll(t, func() bool { return len(b.WindowAsks()) == 1 }, "the popup to be asked of")
	if asks := b.WindowAsks(); asks[0] != "https://t.me/sendgrams?startapp=tonconnect-v__2" {
		t.Errorf("asked to open %v", asks)
	}
	poll(t, func() bool { return len(got()) == 1 }, "the popup to be closed")
	if closed := strings.Join(got(), " "); !strings.Contains(closed, "browsingContext.close") ||
		!strings.Contains(closed, `"pop"`) {
		t.Errorf("closed %s", closed)
	}

	// The page's own navigation is still told of.
	p.event("", "browsingContext.navigationStarted", json.RawMessage(`{"context":"main-context","url":"https://fragment.com/connected"}`))
	if navs := b.Navigations(); len(navs) != 1 || navs[0] != "https://fragment.com/connected" {
		t.Errorf("navigated %v", navs)
	}
}

// The shim's own override of window.open sends its link as the window
// event, which is not a Mini App event: it is a window the client decides
// about, and no event of it reaches the runner.
func TestBridgeWindowOpenMessage(t *testing.T) {
	b := &Bridge{}
	b.message(`{"eventType":"`+windowOpenEvent+`","eventData":"https://t.me/sendgrams?startapp=tonconnect-v__2"}`, "frame", "https://fragment.com")
	b.message(`{"eventType":"web_app_expand","eventData":"{}"}`, "frame", "https://fragment.com")
	if asks := b.WindowAsks(); len(asks) != 1 || asks[0] != "https://t.me/sendgrams?startapp=tonconnect-v__2" {
		t.Errorf("asked to open %v", asks)
	}
	if events := b.Events(); len(events) != 1 || events[0].Type != "web_app_expand" {
		t.Errorf("events %v", events)
	}
}
