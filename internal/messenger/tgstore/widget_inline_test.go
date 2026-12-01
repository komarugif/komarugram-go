// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"compress/zlib"
	"testing"

	"github.com/gotd/td/tg"
)

// A bot's inline result is a preview of the widget it sends, with its
// state and no flags of a message.
func TestInlineWidgetIsAPreview(t *testing.T) {
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	_, _ = zw.Write([]byte("<p>hi</p>"))
	_ = zw.Close()
	m := &tg.BotInlineMessageWidget{Width: 300, Payload: z.Bytes()}
	m.SetChatData("state")
	m.SetPublicData("shared")
	w := convertInlineWidget(m)
	if !w.Preview || w.HTML != "<p>hi</p>" || w.ChatData != "state" || w.PublicData != "shared" || w.Width != 300 || w.CanQuery || w.IsCopy {
		t.Fatalf("got %+v", w)
	}
}
