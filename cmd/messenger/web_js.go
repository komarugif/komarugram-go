// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"os"
	"syscall/js"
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

// persistStore asks the browser not to delete the client's data when room is
// short. It is asked once there is an account to lose: Firefox shows the
// user a question.
func persistStore() {
	if store := js.Global().Get("komarugramStore"); storeKept() && store.Truthy() {
		store.Call("persist")
	}
}
