// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"os"
	"testing"

	"komarugram/internal/testenv"
)

// The browsers the tests start leave their temporary files in a directory
// removed after the run.
func TestMain(m *testing.M) { os.Exit(testenv.RunInTempDir(m)) }
