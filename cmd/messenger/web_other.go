// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package main

import "runtime"

// inBrowser is set when the client runs in a browser's page; see web_js.go.
const inBrowser = false

// oneWindow is whether the accounts take turns in one window: Android has
// one, and a browser's page is one.
const oneWindow = runtime.GOOS == "android"

// asksToNotify is whether the system asks the user before the client may
// show notifications, as Android and browsers do.
const asksToNotify = runtime.GOOS == "android"

// storeKept is set when what the client keeps outlives it.
func storeKept() bool { return true }

// showUnread shows the count of unread chats, in a browser's page only.
func showUnread(int) {}

// onTabLeft calls hidden as the tab of a browser's page is left for another.
func onTabLeft(func() bool) {}

// persistStore asks the browser to keep the client's data.
func persistStore() {}
