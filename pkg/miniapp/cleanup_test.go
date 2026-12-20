// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"errors"
	"os"
	"path/filepath"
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
