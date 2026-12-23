// SPDX-License-Identifier: Unlicense OR MIT

// Package web holds the page that runs the messenger in a browser: the
// HTML, its loader and the file system Go's js/wasm port writes to, kept in
// memory and on the browser's disk. cmd/web-build puts them beside the
// client's WebAssembly and Go's wasm_exec.js. test.html runs a package's
// tests built for js/wasm the same way.
package web

import "embed"

// Files are the page's own files, at the root of the site.
//
//go:embed index.html manifest.json offline.js background.js ticker.js windows.js windows.css semantics.js sandbox.js decoder.js wallet-worker.js cells.js stills.js stickers.js stream.js oto-worklet.js loader.js miniapp.js recorder.js recorder-worker.js recorder-worklet.js crash.js memfs.js store.js store-worker.js test.html test.js
var Files embed.FS
