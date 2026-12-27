// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

// Package wasmcache keeps the decoders' compiled code between starts.
package wasmcache

import (
	"log"
	"os"
	"path/filepath"

	"komarugram/pkg/sandbox"
)

// Use keeps the decoders' compiled code on disk between starts:
// in the cache directory, signed with a key kept in the configuration
// directory, apart from it. Without it they still share code in memory.
func Use() {
	cache, err := os.UserCacheDir()
	if err != nil {
		log.Printf("wasm cache: %v", err)
		return
	}
	config, err := os.UserConfigDir()
	if err != nil {
		log.Printf("wasm cache: %v", err)
		return
	}
	c, err := sandbox.NewDiskCache(filepath.Join(cache, "komarugram-go", "wasm-cache"), filepath.Join(config, "komarugram-go", "wasm-cache.key"))
	if err != nil {
		log.Printf("wasm cache: %v; compiled code is kept in memory only", err)
		return
	}
	sandbox.SetCache(c)
}
