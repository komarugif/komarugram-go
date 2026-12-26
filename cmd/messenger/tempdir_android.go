// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"log"
	"os"
	"path/filepath"
)

// useTempDir gives temporary files a directory of the app's cache: Go's own
// on Android is /data/local/tmp, which is the shell's, and an app cannot
// write there. Android ends an app without a word, so what the run before
// left is removed; an app is one process, and nobody else uses it.
func useTempDir() {
	cache, err := os.UserCacheDir()
	if err != nil {
		log.Printf("temporary files: %v", err)
		return
	}
	dir := filepath.Join(cache, "tmp")
	if err := os.RemoveAll(dir); err != nil {
		log.Printf("temporary files: %v", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("temporary files: %v", err)
		return
	}
	os.Setenv("TMPDIR", dir)
}
