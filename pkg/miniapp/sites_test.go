// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// ownDirs gives the test a home, a configuration and a cache directory of
// its own, and returns the home.
func ownDirs(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for name, dir := range map[string]string{"HOME": "", "USERPROFILE": "", "XDG_CONFIG_HOME": "config", "XDG_CACHE_HOME": "cache", "AppData": "config", "LocalAppData": "cache"} {
		t.Setenv(name, filepath.Join(home, dir))
	}
	return home
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
}

func there(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// The profile of the sites beside the feed comes from where earlier
// versions kept it, among the kitchen's, with what its sites keep and
// without the caches Chromium keeps apart now; a snap's too. Moved again,
// nothing happens; one a browser runs on stays.
func TestMoveSites(t *testing.T) {
	home := ownDirs(t)
	before, err := Profile{}.root()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "config", "client", "miniapp")
	system := "chromium"
	if runtime.GOOS == "windows" {
		system = "webview2"
	}
	old := filepath.Join(before, "apps", "default", "news-sites")
	writeFile(t, filepath.Join(old, "Local State"))
	writeFile(t, filepath.Join(old, "Default", "Cookies"))
	writeFile(t, filepath.Join(old, "Default", "Cache", "data"))
	snapOld := filepath.Join(snapRoot(home, "firefox", before), "apps", "default", "news-sites-firefox")
	writeFile(t, filepath.Join(snapOld, "cookies.sqlite"))
	profilesMu.Lock()
	activeProfiles[old]++
	profilesMu.Unlock()
	if err := MoveSites(root); !errors.Is(err, ErrProfileBusy) || !there(filepath.Join(old, "Default", "Cookies")) {
		t.Fatal("moved from under a browser", err)
	}
	profilesMu.Lock()
	delete(activeProfiles, old)
	profilesMu.Unlock()
	for range 2 {
		if err := MoveSites(root); err != nil {
			t.Fatal(err)
		}
	}
	now := filepath.Join(root, "sites", system)
	if !there(filepath.Join(now, "Default", "Cookies")) || there(filepath.Join(now, "Default", "Cache")) {
		t.Fatal("the profile did not come as it should")
	}
	if !there(filepath.Join(snapRoot(home, "firefox", root), "sites", "firefox", "cookies.sqlite")) {
		t.Fatal("the snap's profile did not come")
	}
	if there(filepath.Dir(before)) || there(snapRoot(home, "firefox", before)) {
		t.Fatal("empty directories stay")
	}
	places := Profile{Storage: Sites, Root: root, App: "firefox"}.Places(false)
	if len(places) != 1 || places[0].Browser != "Firefox, snap firefox" {
		t.Fatal(places)
	}
	// Where the kitchen keeps profiles of its own, they stay.
	writeFile(t, filepath.Join(before, "apps", "default", "kitchen_bot", "Local State"))
	writeFile(t, filepath.Join(old, "Local State"))
	if err := MoveSites(root); !errors.Is(err, fs.ErrExist) || !there(old) || !there(filepath.Join(before, "apps", "default", "kitchen_bot")) {
		t.Fatal("took the place of a profile in use since", err)
	}
}

// An account that is gone takes its profiles along, wherever they are, and
// no other's; while a browser runs on one, all of them stay.
func TestClearAccount(t *testing.T) {
	home := ownDirs(t)
	root := filepath.Join(home, "config", "client", "miniapp")
	cache := cacheRoot(root)
	if cache == "" {
		cache = root
	}
	snap := snapRoot(home, "firefox", root)
	gone := []string{
		filepath.Join(root, "apps", "one", "123", "Local State"), filepath.Join(root, "shared", "one", "Local State"),
		filepath.Join(cache, "apps", "one", "123", "Default", "Cache", "data"), filepath.Join(snap, "apps", "one", "456", "prefs.js"),
	}
	stay := []string{filepath.Join(root, "apps", "two", "123", "Local State"), filepath.Join(root, "sites", "chromium", "Local State")}
	for _, path := range append(append([]string{}, gone...), stay...) {
		writeFile(t, path)
	}
	size := func(_ string, info os.FileInfo) (int64, bool) { return info.Size(), true }
	_, _, release, err := Profile{Root: root, Storage: PerApp, Account: "one", App: "123"}.acquire("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ClearAccount(t.Context(), root, "one", size); !errors.Is(err, ErrProfileBusy) || !there(gone[1]) {
		t.Fatal("cleared under a browser", err)
	}
	release()
	for _, want := range []int64{16, 0} {
		if n, err := ClearAccount(t.Context(), root, "one", size); err != nil || n != want {
			t.Fatal(n, err)
		}
	}
	for _, path := range gone {
		if there(path) {
			t.Error("stays signed in:", path)
		}
	}
	for _, path := range stay {
		if !there(path) {
			t.Error("another's went:", path)
		}
	}
}
