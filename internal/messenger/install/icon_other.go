// SPDX-License-Identifier: Unlicense OR MIT

//go:build (!linux || android) && !windows

package install

// ShowIcon is for desktop files, of Linux.
func ShowIcon(string) error { return nil }
