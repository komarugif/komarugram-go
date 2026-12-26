// SPDX-License-Identifier: Unlicense OR MIT

package appwindow

import (
	"io"
	"log"

	"gioui.org/io/clipboard"

	"komarugram/pkg/intent"
)

// pictureLimit is more than any picture Telegram takes, and less than what
// would end the client for want of memory.
const pictureLimit = 64 << 20

// ClipboardAttachment is the picture on the clipboard: Gio reads only text
// there. It is of the format it was copied in, whatever the type says.
func (w *Window) ClipboardAttachment() (typ string, content []byte) {
	f, err := intent.PastePicture()
	if err != nil {
		log.Printf("clipboard: %v", err)
	}
	if f == nil {
		return "", nil
	}
	defer f.Close()
	content, err = io.ReadAll(io.LimitReader(f, pictureLimit+1))
	if err != nil || len(content) == 0 || len(content) > pictureLimit {
		log.Printf("clipboard: a picture of %d bytes: %v", len(content), err)
		return "", nil
	}
	return clipboard.TypePNG, content
}
