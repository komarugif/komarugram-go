// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package main

// inBrowser is set when the client runs in a browser's page; see web_js.go.
const inBrowser = false

// storeKept is set when what the client keeps outlives it.
func storeKept() bool { return true }

// persistStore asks the browser to keep the client's data.
func persistStore() {}
