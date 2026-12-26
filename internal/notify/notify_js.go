// SPDX-License-Identifier: Unlicense OR MIT

package notify

import (
	"log"
	"sync"
	"syscall/js"

	"komarugram/internal/crash"
)

// New returns the notifier of a browser's page: the Notifications API
// (https://notifications.spec.whatwg.org/). The page shows a notification
// itself, and hears the click on it. Chrome on Android and pages on an
// iPhone's home screen may only show them through the service worker, which
// passes the click on (web/stream.js). Either way none comes once the page
// is closed: that takes Web Push, and a server to push.
func New(app string, _ Balloon) Notifier {
	p := &pageNotifier{shown: map[string]pageNote{}}
	p.clicked = js.FuncOf(func(this js.Value, _ []js.Value) any {
		this.Call("close")
		// Allowed to a page only within the click.
		js.Global().Call("focus")
		p.open(this.Get("tag").String())
		return nil
	})
	p.message = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if data := args[0].Get("data"); data.Type() == js.TypeObject && data.Get("notified").Type() == js.TypeString {
			p.open(data.Get("notified").String())
		}
		return nil
	})
	if workers := serviceWorkers(); workers.Truthy() {
		workers.Call("addEventListener", "message", p.message)
		// The worker's notifications outlive their page: a page before
		// this one is not there to open their chats.
		closeWorkers()
	}
	return p
}

type pageNotifier struct {
	clicked, message js.Func

	mu sync.Mutex
	// shown are the notifications by their tags. One stays here after it is
	// gone from the screen: it may still be clicked in the system's list.
	shown map[string]pageNote
}

type pageNote struct {
	open func(token string)
	// note is the page's Notification, undefined for one of the worker's.
	note js.Value
}

func (p *pageNotifier) Show(n Notification) {
	if Allowed() != Granted {
		return
	}
	options := map[string]any{
		"body": clip(n.Body, 1000),
		"icon": "icon-192.png",
		"tag":  n.Tag,
		// A new message is told of again, in place of the one before.
		"renotify": n.Tag != "",
		"silent":   !n.Sound,
		"data":     map[string]any{"page": pageAddress()},
	}
	title := clip(n.Title, 200)
	// Known before it is shown, for a click to find it.
	note := pageNote{open: n.Open}
	p.keep(n.Tag, note)
	shown, ok := construct(title, options)
	if !ok {
		showByWorker(title, options)
		return
	}
	shown.Set("onclick", p.clicked)
	note.note = shown
	p.keep(n.Tag, note)
}

func (p *pageNotifier) keep(tag string, n pageNote) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.shown[tag] = n
}

func (p *pageNotifier) open(tag string) {
	p.mu.Lock()
	n, ok := p.shown[tag]
	delete(p.shown, tag)
	p.mu.Unlock()
	if !ok || n.open == nil {
		return
	}
	go func() {
		defer crash.Recover("open a notification", nil)
		n.open("")
	}()
}

func (p *pageNotifier) Clicked(string) {}

func (p *pageNotifier) Close() {
	p.mu.Lock()
	shown := p.shown
	p.shown = map[string]pageNote{}
	p.mu.Unlock()
	for _, n := range shown {
		if n.note.Truthy() {
			n.note.Call("close")
		}
	}
	closeWorkers()
}

// construct makes a Notification of the page's own; it reports false where
// the browser leaves them to service workers.
func construct(title string, options map[string]any) (n js.Value, ok bool) {
	defer func() {
		if p := recover(); p != nil {
			if _, thrown := p.(js.Error); !thrown {
				panic(p)
			}
			ok = false
		}
	}()
	return js.Global().Get("Notification").New(title, options), true
}

func showByWorker(title string, options map[string]any) {
	withRegistration(func(registration js.Value) {
		then(registration.Call("showNotification", title, options), func(js.Value) {})
	})
}

// closeWorkers closes the notifications the service worker shows for pages
// at this address.
func closeWorkers() {
	withRegistration(func(registration js.Value) {
		if registration.Get("getNotifications").Type() != js.TypeFunction {
			return
		}
		then(registration.Call("getNotifications"), func(notes js.Value) {
			for i := range notes.Length() {
				n := notes.Index(i)
				if data := n.Get("data"); data.Type() == js.TypeObject && data.Get("page").String() == pageAddress() {
					n.Call("close")
				}
			}
		})
	})
}

func pageAddress() string { return js.Global().Get("location").Get("href").String() }

// serviceWorkers is undefined where the browser has none, as without HTTPS.
func serviceWorkers() js.Value { return js.Global().Get("navigator").Get("serviceWorker") }

func withRegistration(f func(js.Value)) {
	workers := serviceWorkers()
	if !workers.Truthy() {
		return
	}
	then(workers.Call("getRegistration"), func(registration js.Value) {
		if registration.Truthy() {
			f(registration)
		}
	})
}

// then calls f with what promise gives, without waiting for it.
func then(promise js.Value, f func(js.Value)) {
	var done, failed js.Func
	release := func() {
		done.Release()
		failed.Release()
	}
	done = js.FuncOf(func(_ js.Value, args []js.Value) any {
		release()
		f(args[0])
		return nil
	})
	failed = js.FuncOf(func(_ js.Value, args []js.Value) any {
		release()
		log.Printf("notifications: %s", args[0].Call("toString").String())
		return nil
	})
	promise.Call("then", done, failed)
}

// Allowed reports whether the browser lets the client show notifications.
func Allowed() Permission {
	notification := js.Global().Get("Notification")
	if !notification.Truthy() || !js.Global().Get("isSecureContext").Truthy() {
		return Unsupported
	}
	switch notification.Get("permission").String() {
	case "granted":
		return Granted
	case "denied":
		return Denied
	}
	return Askable
}

// Ask has the browser ask the user, and calls done once it has an answer,
// which Allowed gives. Browsers ask only soon after a click or a key.
func Ask(done func()) {
	if Allowed() != Askable {
		done()
		return
	}
	asked := js.Global().Get("Notification").Call("requestPermission")
	if !asked.Truthy() {
		done()
		return
	}
	then(asked, func(js.Value) { done() })
}
