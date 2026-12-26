// SPDX-License-Identifier: Unlicense OR MIT

//go:build windows && (amd64 || arm64)

package appicon

import "unsafe"

// Sizes of BITMAPINFOHEADER and ICONINFO on 64-bit Windows.
var (
	_ [unsafe.Sizeof(bitmapInfoHeader{}) - 40]struct{}
	_ [40 - unsafe.Sizeof(bitmapInfoHeader{})]struct{}
	_ [unsafe.Sizeof(iconInfo{}) - 32]struct{}
	_ [32 - unsafe.Sizeof(iconInfo{})]struct{}
)
