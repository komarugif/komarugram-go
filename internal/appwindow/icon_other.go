// SPDX-License-Identifier: Unlicense OR MIT

//go:build !windows

package appwindow

type windowIcons struct{}

func applyWindowIcon(uintptr, string) (windowIcons, bool) { return windowIcons{}, false }
func destroyWindowIcons(*windowIcons)                     {}
