// SPDX-License-Identifier: Unlicense OR MIT

package accountrun

import (
	"errors"
	"path/filepath"
	"testing"

	"komarugram/internal/messenger/security"
)

// An account whose local data another process has encrypted since is not
// opened: its cache and its session would be written as they were before.
func TestDoesNotOpenWhatAnotherProcessSwitched(t *testing.T) {
	path := filepath.Join(t.TempDir(), "security.json")
	stale, err := security.OpenPath(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := security.OpenPath(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Enable(t.Context(), "pass"); err != nil {
		t.Fatal(err)
	}
	if err := (Runner{Security: stale}).runClient(t.Context(), nil, nil); !errors.Is(err, security.ErrChanged) {
		t.Errorf("run: %v", err)
	}
}
