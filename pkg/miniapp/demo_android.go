// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"
)

// demoDir is where the demo's files are, for Page.java to read.
var demoDir atomic.Pointer[string]

func demoFiles() string {
	if dir := demoDir.Load(); dir != nil {
		return *dir
	}
	return ""
}

// demoInPage is the address of the demo, on a host no network has: Android
// lets a page load nothing over plain HTTP, and Page.java answers for it.
func demoInPage() string {
	dir, err := writeDemo()
	if err != nil {
		log.Printf("mini apps: the demo's files: %v", err)
		return ""
	}
	demoDir.Store(&dir)
	return "https://demo.miniapp.invalid/app.html"
}

func writeDemo() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, DemoPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	files := DemoFiles()
	return dir, fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, filepath.Base(name)), data, 0o600)
	})
}
