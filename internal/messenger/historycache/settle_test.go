// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Settle works on the database as it is open, and says where nothing is kept.
func TestSettle(t *testing.T) {
	c, err := Open(filepath.Join(t.TempDir(), "cache"), "1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Put(t.Context(), "wallet-journal/x", 1); err != nil {
		t.Fatal(err)
	}
	err = c.Settle()
	if kept := runtime.GOOS != "js" || os.Getenv("KOMARUGRAM_STORE") == "disk"; kept && err != nil || !kept && !errors.Is(err, ErrNotKept) {
		t.Fatal(err)
	}
	var v int
	if ok, err := c.Get(t.Context(), "wallet-journal/x", &v); !ok || err != nil || v != 1 {
		t.Fatalf("after settling: %v %v %v", v, ok, err)
	}
}
