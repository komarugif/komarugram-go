// SPDX-License-Identifier: Unlicense OR MIT

package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"komarugram/internal/messenger/model"
)

// The shared data is told by owner: a Mini App profile by its account and
// bot, one of earlier versions by its bot alone, and the decoders, emoji,
// crash reports and settings each apart; an account's own files are its.
func TestInventory(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	a := model.AccountStorage{ID: "acc"}
	// The demo's account has an empty id; its profiles are in "default".
	demo := model.AccountStorage{}
	var s model.StorageSnapshot
	files := map[string]int{
		"accounts/acc/history.db.plain":            4096,
		"miniapp/apps/acc/777/Default/Cookies":     8192,
		"miniapp/apps/acc/example.com/Local State": 4096,
		"miniapp/shared/acc/Default/Preferences":   4096,
		"miniapp/apps/555/Default/Cookies":         4096,
		"miniapp/apps/555/Local State":             4096,
		"miniapp/apps/gone/777/Local State":        4096,
		"miniapp/shared/gone/Local State":          4096,
		"miniapp/sites/firefox/cookies.sqlite":     4096,
		"miniapp/apps/default/42/Default/Cookies":  4096,
		"avcdec-1.wasm.zst":                        4096,
		"wasm-cache/linux-amd64-1/2a":              4096,
		"emoji/apple/sprites":                      4096,
		"crashes/panic.txt":                        4096,
		"settings.json":                            4096,
		"locks/acc":                                4096,
	}
	for name, size := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// A browser run by snap keeps the same bot's profile, and one of its
	// own, among the snap's files.
	key := sha256.Sum256([]byte(filepath.Join(root, "miniapp")))
	snap := filepath.Join(home, "snap", "firefox", "common", "komarugram-go", "miniapp", hex.EncodeToString(key[:8]))
	for _, app := range []string{"777", "888"} {
		path := filepath.Join(snap, "apps", "acc", app, "cookies.sqlite")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, 1<<20), 0600); err != nil {
			t.Fatal(err)
		}
	}
	inventory(t.Context(), &s, []string{root, root}, map[string]*model.AccountStorage{filepath.Join(root, "accounts", "acc"): &a, filepath.Join(root, "accounts", "demo"): &demo})
	if len(s.Volumes) != 1 || a.Footprint <= 0 || s.Volumes[0].Used != s.Shared+a.Footprint {
		t.Fatal(s, a)
	}
	got := map[shareKey]bool{}
	var sum int64
	for _, sh := range s.Shares {
		got[shareKey{sh.Kind, sh.Account, sh.App, sh.Legacy, sh.Sites, sh.Gone}] = sh.Bytes > 0
		if sh.App == "777" && sh.Bytes <= 1<<20 {
			t.Errorf("the bot's profiles make %d bytes, one of them only", sh.Bytes)
		}
		sum += sh.Bytes
	}
	if sum != s.Shared {
		t.Fatalf("the shares make %d of %d", sum, s.Shared)
	}
	for _, k := range []shareKey{
		{kind: model.ShareMiniApps, account: "acc", app: "777", legacy: false}, {kind: model.ShareMiniApps, account: "acc", app: "888", legacy: false}, {kind: model.ShareMiniApps, account: "acc", app: "example.com", legacy: false},
		{kind: model.ShareMiniApps, account: "acc", app: "", legacy: false}, {kind: model.ShareMiniApps, account: "", app: "555", legacy: true},
		{kind: model.ShareMiniApps, account: "", app: "42", legacy: false},
		{kind: model.ShareDecoders}, {kind: model.ShareEmoji}, {kind: model.ShareCrashes},
		{kind: model.ShareSettings}, {kind: model.ShareOther},
		{kind: model.ShareMiniApps, app: "firefox", sites: true}, {kind: model.ShareMiniApps, account: "gone", gone: true},
	} {
		if !got[k] {
			t.Errorf("no share %+v in %+v", k, s.Shares)
		}
	}
	if len(got) != 13 {
		t.Errorf("shares %+v", s.Shares)
	}
}

// Chromium keeps a profile's caches in the application's own cache
// directory: they are the profile's, counted once.
func TestInventoryChromiumCaches(t *testing.T) {
	base := t.TempDir()
	for name, dir := range map[string]string{"HOME": "", "XDG_CONFIG_HOME": "config", "XDG_CACHE_HOME": "cache", "AppData": "config", "LocalAppData": "cache"} {
		t.Setenv(name, filepath.Join(base, dir))
	}
	var roots []string
	for _, dir := range []func() (string, error){os.UserConfigDir, os.UserCacheDir} {
		root, err := dir()
		if err != nil {
			t.Fatal(err)
		}
		root = filepath.Join(root, "komarugram-go")
		path := filepath.Join(root, "miniapp", "apps", "acc", "777", "Default", "Cache", "data")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, 1<<20), 0600); err != nil {
			t.Fatal(err)
		}
		roots = append(roots, root)
	}
	var s model.StorageSnapshot
	inventory(t.Context(), &s, roots, map[string]*model.AccountStorage{filepath.Join(roots[0], "accounts", "acc"): {ID: "acc"}})
	if len(s.Shares) != 1 || s.Shares[0].App != "777" || s.Shares[0].Bytes < 2<<20 || s.Shares[0].Bytes >= 3<<20 {
		t.Fatal(s.Shares)
	}
}
