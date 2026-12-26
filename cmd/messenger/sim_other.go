// SPDX-License-Identifier: Unlicense OR MIT

//go:build !android

package main

// hasSIM is false where the client runs on no phone.
func hasSIM() bool { return false }
