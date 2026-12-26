// SPDX-License-Identifier: Unlicense OR MIT

//go:build !android

package appicon

// SetLauncher is Android's: elsewhere the windows bring their icon.
func SetLauncher(string) error { return nil }
