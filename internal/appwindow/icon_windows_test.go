// SPDX-License-Identifier: Unlicense OR MIT

package appwindow

import (
	"encoding/binary"
	"testing"

	"komarugram/internal/appicon"
)

func TestCachedWindowIconsWindows(t *testing.T) {
	for _, name := range appicon.All {
		icons := cachedWindowIcons(name)
		if icons.small == 0 || icons.big == 0 {
			t.Fatalf("cachedWindowIcons(%q) = %+v, want non-zero HICONs", name, icons)
		}
		ico, err := encodeICO(name)
		if err != nil {
			t.Fatalf("encodeICO(%q): %v", name, err)
		}
		if len(ico) < 22 || binary.LittleEndian.Uint16(ico[0:2]) != 0 || binary.LittleEndian.Uint16(ico[2:4]) != 1 || binary.LittleEndian.Uint16(ico[4:6]) != 7 {
			t.Fatalf("encodeICO(%q) invalid ICO header: len=%d", name, len(ico))
		}
	}
}
