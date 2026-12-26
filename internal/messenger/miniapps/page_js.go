// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"syscall/js"
	"time"

	"komarugram/pkg/miniapp"
)

const (
	// inPage is set where the client is a page itself, and shows Mini Apps in
	// frames of it.
	inPage = true
	// platform is the name Telegram's own web clients give.
	platform = "web"
	// pageFrame names the app's page, the only frame there is to answer.
	pageFrame = "page"
)

var errPageOnly = errors.New("not in a browser's page")

// pageApp is a Mini App in a frame of the page (web/miniapp.js).
type pageApp struct {
	app   js.Value
	funcs []js.Func

	mu     sync.Mutex
	events []miniapp.Event
	ended  bool
}

// openInPage opens the app at base in a window of the page's.
func openInPage(base string, params miniapp.Params, l Launch) (app App, err error) {
	apps := js.Global().Get("komarugramMiniApps")
	if !apps.Truthy() {
		return nil, errPageOnly
	}
	a := new(pageApp)
	told := js.FuncOf(func(_ js.Value, args []js.Value) any {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.events = append(a.events, miniapp.Event{Type: args[0].String(), Data: args[1].String(),
			Frame: pageFrame, Origin: a.app.Call("origin").String(), At: time.Now()})
		return nil
	})
	closed := js.FuncOf(func(js.Value, []js.Value) any {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.ended = true
		return nil
	})
	a.funcs = []js.Func{told, closed}
	defer func() {
		// What the page throws is a panic here.
		if thrown, ok := recover().(js.Error); ok {
			a.release()
			app, err = nil, fmt.Errorf("mini app: %w", thrown)
		}
	}()
	a.app = apps.Call("open", map[string]any{
		"address": base + "#" + params.Fragment(),
		"title":   l.Title,
		"theme":   l.Request.Theme,
		"texts": map[string]any{"silent": l.Silent, "tab": l.NewTab,
			"ok": l.Words.OK, "close": l.Words.Close, "cancel": l.Words.Cancel},
		"told":   told,
		"closed": closed,
	})
	return a, nil
}

func (a *pageApp) release() {
	for _, f := range a.funcs {
		f.Release()
	}
	a.funcs = nil
}

func (a *pageApp) Events() []miniapp.Event {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.events)
}

func (a *pageApp) Send(_ context.Context, eventType, data string) error {
	a.app.Call("send", eventType, data)
	return nil
}

// SendTo answers the page if it is still the one that asked.
func (a *pageApp) SendTo(ctx context.Context, frame, origin, eventType, data string) error {
	if frame != pageFrame || origin != a.PageOrigin() {
		return errors.New("the page that asked is gone")
	}
	return a.Send(ctx, eventType, data)
}

func (a *pageApp) PageOrigin() string { return a.app.Call("origin").String() }

// Navigations: a page is not told where its frames go.
func (a *pageApp) Navigations() []string { return nil }

// WindowAsks: the browser opens the app's windows itself, as tabs.
func (a *pageApp) WindowAsks() []string { return nil }

func (a *pageApp) Navigate(context.Context, string) error { return errPageOnly }

// Eval: nothing runs in a page of another site. The buttons are around it.
func (a *pageApp) Eval(context.Context, string) (string, error) { return "", errPageOnly }

func (a *pageApp) Running() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.ended
}

func (a *pageApp) Err() error { return nil }

func (a *pageApp) Close() {
	a.app.Call("close")
	a.release()
}
