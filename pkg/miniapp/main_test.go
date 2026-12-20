// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"os"
	"testing"

	"komarugram/internal/testenv"
)

// The browsers the tests start leave their temporary files in a directory
// removed after the run.
func TestMain(m *testing.M) {
	if runWithAppKit != nil {
		runWithAppKit(m)
		return
	}
	os.Exit(testenv.RunInTempDir(m))
}

var runWithAppKit func(*testing.M)
