// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"io"

	"gioui.org/io/clipboard"
	"gioui.org/layout"
)

// copyPicture puts a PNG picture on the clipboard, and returns what to tell of
// it: done, or why it failed.
func copyPicture(gtx layout.Context, png []byte, done string) string {
	if taken, err := copySystemPicture(png); err != nil {
		return mediaErrorText(err)
	} else if taken {
		return done
	}
	gtx.Execute(clipboard.WriteCmd{Type: clipboard.TypePNG, Data: io.NopCloser(bytes.NewReader(png))})
	return done
}
