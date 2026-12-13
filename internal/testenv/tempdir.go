// SPDX-License-Identifier: Unlicense OR MIT

package testenv

import (
	"fmt"
	"os"
	"testing"
)

// RunInTempDir runs m's tests, from a TestMain, with the system's temporary
// directory at one of their own inside it, removed after them. A program the
// tests start inherits it: a browser leaves its temporary files there, which
// Chrome does not remove when it is stopped (com.google.Chrome.*, its
// url_fetcher directories). Inside the system's temporary directory, it is
// as visible as that is to a browser in a flatpak.
func RunInTempDir(m *testing.M) int {
	dir, err := os.MkdirTemp("", "komarugram-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "testenv:", err)
		return m.Run()
	}
	defer os.RemoveAll(dir)
	// TMPDIR on Unix, TMP and TEMP on Windows: os.TempDir reads them, and
	// so do the programs started.
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		os.Setenv(name, dir)
	}
	return m.Run()
}
