// SPDX-License-Identifier: Unlicense OR MIT

package appwindow

import (
	"testing"

	"komarugram/internal/appicon"
)

func TestCachedWindowIconsWindows(t *testing.T) {
	for _, name := range appicon.All {
		icons := cachedWindowIcons(name)
		if icons.small == 0 || icons.big == 0 {
			t.Fatalf("cachedWindowIcons(%q) = %+v, want non-zero HICONs", name, icons)
		}
	}
}
