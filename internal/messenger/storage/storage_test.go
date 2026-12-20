// SPDX-License-Identifier: Unlicense OR MIT

package storage

import (
	"komarugram/internal/messenger/model"
	"os"
	"path/filepath"
	"testing"
)

func TestInventory(t *testing.T) {
	root := t.TempDir()
	var a model.AccountStorage
	var s model.StorageSnapshot
	for _, dir := range []string{"account", "emoji"} {
		path := filepath.Join(root, dir)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "file"), make([]byte, 16384), 0600); err != nil {
			t.Fatal(err)
		}
	}
	inventory(t.Context(), &s, []string{root, root}, map[string]*model.AccountStorage{filepath.Join(root, "account"): &a})
	if len(s.Volumes) != 1 || a.Footprint <= 0 || s.Shared != a.Footprint || s.Volumes[0].Used != s.Shared+a.Footprint {
		t.Fatal(s, a)
	}
}
