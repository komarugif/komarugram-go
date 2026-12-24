// SPDX-License-Identifier: Unlicense OR MIT

//go:build !android && (!darwin || ios || !cgo)

package appwindow

// ClipboardAttachment leaves clipboard reads to Gio.
func (w *Window) ClipboardAttachment() (string, []byte) { return "", nil }
