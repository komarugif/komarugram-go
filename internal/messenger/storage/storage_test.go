// SPDX-License-Identifier: Unlicense OR MIT

package storage

import (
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
	inventory(t.Context(), &s, []string{root, root}, map[string]*model.AccountStorage{filepath.Join(root, "accounts", "acc"): &a, filepath.Join(root, "accounts", "demo"): &demo})
	if len(s.Volumes) != 1 || a.Footprint <= 0 || s.Volumes[0].Used != s.Shared+a.Footprint {
		t.Fatal(s, a)
	}
	got := map[shareKey]bool{}
	var sum int64
	for _, sh := range s.Shares {
		got[shareKey{sh.Kind, sh.Account, sh.App, sh.Legacy}] = sh.Bytes > 0
		sum += sh.Bytes
	}
	if sum != s.Shared {
		t.Fatalf("the shares make %d of %d", sum, s.Shared)
	}
	for _, k := range []shareKey{
		{model.ShareMiniApps, "acc", "777", false}, {model.ShareMiniApps, "acc", "example.com", false},
		{model.ShareMiniApps, "acc", "", false}, {model.ShareMiniApps, "", "555", true},
		{model.ShareMiniApps, "", "42", false},
		{kind: model.ShareDecoders}, {kind: model.ShareEmoji}, {kind: model.ShareCrashes},
		{kind: model.ShareSettings}, {kind: model.ShareOther},
	} {
		if !got[k] {
			t.Errorf("no share %+v in %+v", k, s.Shares)
		}
	}
	if len(got) != 10 {
		t.Errorf("shares %+v", s.Shares)
	}
}
