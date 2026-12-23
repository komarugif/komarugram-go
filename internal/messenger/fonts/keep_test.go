// SPDX-License-Identifier: Unlicense OR MIT

package fonts

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
)

func TestKeep(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fonts")
	exists := func(path string) bool {
		_, err := os.Stat(path)
		return !errors.Is(err, os.ErrNotExist)
	}
	keep := func(name string, data []byte) string {
		t.Helper()
		kept, err := Keep(dir, write(t, name, data))
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(kept) != name {
			t.Errorf("%s is kept as %s", name, kept)
		}
		return kept
	}
	first := keep("First Font.ttf", goregular.TTF)
	// Another window prunes before the choice is saved.
	Prune(dir, Files{})
	if !exists(first) {
		t.Fatal("a font just chosen was removed")
	}
	Prune(dir, Files{Text: first})
	second := keep("second.ttf", gomono.TTF)
	Prune(dir, Files{Text: second})
	if exists(first) || !exists(second) {
		t.Errorf("after another is chosen: the first %v, the second %v", exists(first), exists(second))
	}
	// The same file for another role, turned down there.
	again := keep("second.ttf", gomono.TTF)
	Forget(dir, again, Files{Text: second})
	if !exists(second) {
		t.Error("a font in use was removed")
	}
	Prune(dir, Files{})
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("left after a reset: %v", left)
	}
}
