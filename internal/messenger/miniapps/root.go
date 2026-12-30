// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"os"
	"path/filepath"
)

// Root is where the browser profiles of Mini Apps and of the sites
// shown in the window are kept, "" when the system tells no directory.
func Root() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "komarugram-go", "miniapp")
}
