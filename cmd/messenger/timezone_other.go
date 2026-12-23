// SPDX-License-Identifier: Unlicense OR MIT

//go:build !android

package main

// useTimeZone does nothing where Go knows the system's time zone.
func useTimeZone() {}
