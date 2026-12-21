// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClearProfile(t *testing.T) {
	p := Profile{Root: t.TempDir(), Account: "one", Storage: PerApp, App: "123"}
	dir, _, release, err := p.acquire("")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	allocation := func(_ string, info os.FileInfo) (int64, bool) { return info.Size(), true }
	if err := os.WriteFile(filepath.Join(dir, "Cookies"), []byte("site"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Clear(t.Context(), false, allocation); !errors.Is(err, ErrProfileBusy) {
		t.Fatal(err)
	}
	release()
	// What Firefox leaves when it quits and Chromium when it is killed is
	// no browser running.
	if err := os.WriteFile(filepath.Join(dir, ".parentlock"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lock", "SingletonLock"} {
		if err := os.Symlink("127.0.1.1:+1", filepath.Join(dir, name)); err != nil {
			t.Log("no links here:", err)
		}
	}
	// One an earlier run of the client left running answers on its port.
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	port := server.URL[strings.LastIndex(server.URL, ":")+1:]
	if err := os.WriteFile(filepath.Join(dir, "DevToolsActivePort"), []byte(port+"\n/devtools"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Clear(t.Context(), false, allocation); !errors.Is(err, ErrProfileBusy) {
		t.Fatal("cleared under a running browser", err)
	}
	server.Close()
	if n, err := p.Clear(t.Context(), false, allocation); err != nil || n != 4 {
		t.Fatal(n, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("profile left behind", err)
	}
	elsewhere := t.TempDir()
	if os.Symlink(elsewhere, dir) == nil {
		if _, err := p.Clear(t.Context(), false, allocation); err == nil {
			t.Fatal("accepted a symlink")
		}
	}
}

// A browser run by snap keeps the profile among the snap's own files: it is
// cleared there too, whichever browser is used now.
func TestClearSnapProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	p := Profile{Root: filepath.Join(home, "config", "miniapp"), Account: "one", Storage: PerApp, App: "123"}
	allocation := func(_ string, info os.FileInfo) (int64, bool) { return info.Size(), true }
	if _, err := p.Clear(t.Context(), false, allocation); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("cleared what is not there", err)
	}
	write := func(root, app string) string {
		t.Helper()
		dir := filepath.Join(root, "apps", "one", app)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cookies.sqlite"), []byte("site"), 0600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	snap := snapRoot(home, "firefox", p.Root)
	gone := []string{write(snap, "123"), write(p.Root, "123")}
	stay := []string{write(snap, "456"), write(p.Root, "456"), write(snapRoot(home, "firefox", "/another"), "123")}
	if n, err := p.Clear(t.Context(), false, allocation); err != nil || n != 8 {
		t.Fatal(n, err)
	}
	for _, dir := range gone {
		if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Error("profile left behind", dir, err)
		}
	}
	for _, dir := range stay {
		if _, err := os.Stat(dir); err != nil {
			t.Error("another profile went", err)
		}
	}
}

// A directory without its write permission, as one copied from a read-only
// installation, goes with the rest: the profile was emptied around it, and
// stayed.
func TestClearReadOnlyProfile(t *testing.T) {
	p := Profile{Root: t.TempDir(), Account: "one", Storage: PerApp, App: "123"}
	dir := filepath.Join(p.Root, "apps", "one", "123")
	var closed []string
	for name, mode := range map[string]os.FileMode{"WidevineCdm/linux": 0500, "Extensions/a": 0} {
		sub := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(sub, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "file"), []byte("data"), 0400); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(sub, mode); err != nil {
			t.Fatal(err)
		}
		closed = append(closed, sub)
	}
	t.Cleanup(func() {
		for _, sub := range closed {
			os.Chmod(sub, 0700)
		}
	})
	n, err := p.Clear(t.Context(), false, func(_ string, info os.FileInfo) (int64, bool) { return info.Size(), true })
	if err != nil || n != 8 {
		t.Fatal(n, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("profile left behind", err)
	}
}

// Chromium keeps the caches of a profile in the configuration directory at
// the same path in the cache directory: both go, and what an earlier
// clearing left of one goes too.
func TestClearChromiumCaches(t *testing.T) {
	base := t.TempDir()
	for name, value := range map[string]string{"HOME": base, "XDG_CONFIG_HOME": filepath.Join(base, "config"), "XDG_CACHE_HOME": filepath.Join(base, "cache"),
		"AppData": filepath.Join(base, "config"), "LocalAppData": filepath.Join(base, "cache")} {
		t.Setenv(name, value)
	}
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	p := Profile{Root: filepath.Join(config, "client", "miniapp"), Account: "one", Storage: PerApp, App: "123"}
	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	size := func(_ string, info os.FileInfo) (int64, bool) { return info.Size(), true }
	caches := filepath.Join(cache, "client", "miniapp", "apps", "one", "123")
	for _, legacy := range []bool{false, true} {
		dir := filepath.Join(p.Root, "apps", "one", "123")
		if legacy {
			dir, caches = filepath.Join(p.Root, "apps", "123"), filepath.Join(cache, "client", "miniapp", "apps", "123")
		}
		for _, want := range []int64{8, 4} {
			if want == 8 {
				write(filepath.Join(dir, "Local State"))
			}
			write(filepath.Join(caches, "Default", "Cache", "data"))
			places := p.Places(legacy)
			if len(places) != int(want/4) || places[len(places)-1] != (Place{caches, "Chromium's cache"}) {
				t.Fatal(places)
			}
			if n, err := p.Clear(t.Context(), legacy, size); err != nil || n != want {
				t.Fatal(legacy, n, err)
			}
			if left := p.Places(legacy); len(left) != 0 {
				t.Fatal("left behind", left)
			}
		}
	}
}
