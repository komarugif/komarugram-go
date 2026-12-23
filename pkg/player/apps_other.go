// SPDX-License-Identifier: Unlicense OR MIT

//go:build !android

package player

// HandsOver tells a system whose players are handed a file (HandOver)
// rather than started and driven (Open).
const HandsOver = false

func appPackage(Kind) string { return "" }

func appVersion(Kind) (string, bool) { return "", false }

// HandOver gives source to the app kind, where there are such.
func HandOver(Kind, string, Media) error { return ErrNoApp }
