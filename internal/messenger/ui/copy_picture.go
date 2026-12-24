// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"io"

	"gioui.org/io/clipboard"
	"gioui.org/layout"
)

// copyPicture puts a PNG picture on the clipboard.
func copyPicture(gtx layout.Context, png []byte) {
	if copySystemPicture(png) {
		return
	}
	gtx.Execute(clipboard.WriteCmd{Type: clipboard.TypePNG, Data: io.NopCloser(bytes.NewReader(png))})
}
