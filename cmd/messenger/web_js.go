// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"os"
	"syscall/js"

	"komarugram/internal/crash"
)

// inBrowser is set when the client runs in a browser's page (GOOS=js), on
// the page's file system (web/memfs.js).
const inBrowser = true

// oneWindow has the accounts take turns in the page's window; see
// web_other.go.
const oneWindow = true

// asksToNotify is whether the browser asks the user first; see web_other.go.
const asksToNotify = true

// storeKept reports whether what the client keeps is on the browser's disk
// (web/store.js), and outlives the page. Without one, as in a page without
// HTTPS, it is in the page's memory. The page's loader tells.
func storeKept() bool { return os.Getenv("KOMARUGRAM_STORE") == "disk" }

// showUnread puts the count of unread chats in the page's title and on the
// icon of an installed page (web/background.js).
func showUnread(n int) {
	if page := js.Global().Get("komarugramBackground"); page.Truthy() {
		page.Call("unread", n)
	}
}

// onTabLeft calls hidden as the page goes out of sight, its tab left for
// another or its window minimized: Gio tells of neither. Where hidden says that
// the client is locked, the page is covered (web/background.js): it draws
// nothing while it is hidden, and would come back with the chats it showed.
func onTabLeft(hidden func() bool) {
	document := js.Global().Get("document")
	document.Call("addEventListener", "visibilitychange", js.FuncOf(func(js.Value, []js.Value) any {
		if !document.Get("hidden").Bool() {
			return nil
		}
		// Not here: a lock another goroutine holds over a write to the
		// browser's disk would never be let go.
		go func() {
			defer crash.Recover("tab left", nil)
			if page := js.Global().Get("komarugramBackground"); hidden() && page.Truthy() {
				page.Call("cover")
			}
		}()
		return nil
	}))
}

// persistStore asks the browser not to delete the client's data when room is
// short. It is asked once there is an account to lose: Firefox shows the
// user a question.
func persistStore() {
	if store := js.Global().Get("komarugramStore"); storeKept() && store.Truthy() {
		store.Call("persist")
	}
}
