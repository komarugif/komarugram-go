// SPDX-License-Identifier: Unlicense OR MIT

//go:build !android

package ui

// copySystemPicture is for where Gio's clipboard takes no picture.
func copySystemPicture([]byte) (bool, error) { return false, nil }
