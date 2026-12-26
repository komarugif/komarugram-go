// SPDX-License-Identifier: Unlicense OR MIT

//go:build !android

package miniapp

// Uploading reports whether the system's dialog for the files a page asked for
// covers the client, as on Android.
func Uploading() bool { return false }
