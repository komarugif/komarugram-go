// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// siteApp names the profile of embedded sites by the engine it is of,
// whose profiles nothing of another's can read.
func siteApp(e engine) string {
	switch e {
	case engineFirefox:
		return "firefox"
	case engineWebView2:
		return "webview2"
	}
	return "chromium"
}

// MoveSites brings to root the profile of embedded sites earlier versions
// kept elsewhere: among the Mini Apps of the default root, the kitchen's in
// the cache directory, or of that root in a snap's files. One a browser
// runs on, or that has another in its place already, stays where it is.
func MoveSites(root string) error {
	if root == "" {
		return nil
	}
	before, err := Profile{}.root()
	if err != nil {
		return err
	}
	profilesMu.Lock()
	defer profilesMu.Unlock()
	places := [][2]string{{before, root}}
	if home, err := os.UserHomeDir(); err == nil {
		snaps, _ := os.ReadDir(filepath.Join(home, "snap"))
		for _, snap := range snaps {
			places = append(places, [2]string{snapRoot(home, snap.Name(), before), snapRoot(home, snap.Name(), root)})
		}
	}
	system := engineChromium
	if runtime.GOOS == "windows" {
		system = engineWebView2
	}
	var failed error
	for _, place := range places {
		for name, e := range map[string]engine{"news-sites": system, "news-sites-firefox": engineFirefox} {
			from := filepath.Join(place[0], "apps", "default", name)
			to := filepath.Join(append([]string{place[1]}, Profile{Storage: Sites, Root: root, App: siteApp(e)}.parts(false)...)...)
			if err := moveProfile(from, to); err != nil {
				failed = errors.Join(failed, fmt.Errorf("move the profile of sites: %w", err))
				continue
			}
			// What held it alone goes with it; a directory that holds
			// more is not empty, and stays.
			for dir := filepath.Dir(from); dir != filepath.Dir(filepath.Dir(place[0])); dir = filepath.Dir(dir) {
				if os.Remove(dir) != nil {
					break
				}
			}
		}
	}
	return failed
}

// moveProfile moves the profile in from to to, by copying where they are on
// different volumes. It does nothing without one. It runs with profilesMu
// held.
func moveProfile(from, to string) error {
	info, err := os.Lstat(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s: %w", from, fs.ErrInvalid)
	}
	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("%s: %w", to, fs.ErrExist)
	}
	if inUse(from) {
		return fmt.Errorf("%s: %w", from, ErrProfileBusy)
	}
	// Chromium keeps the caches of a profile in the configuration
	// directory apart (cacheRoot): these would stay unused.
	for _, name := range []string{"Cache", "Code Cache"} {
		_ = os.RemoveAll(filepath.Join(from, "Default", name))
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	if os.Rename(from, to) == nil {
		return nil
	}
	// Copied beside its place first: one cut short is not taken for it.
	copied := to + ".moving"
	if err := os.RemoveAll(copied); err != nil {
		return err
	}
	if err := os.CopyFS(copied, os.DirFS(from)); err != nil {
		_ = os.RemoveAll(copied)
		return err
	}
	if err := os.Rename(copied, to); err != nil {
		return err
	}
	return os.RemoveAll(from)
}
