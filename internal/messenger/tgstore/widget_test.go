// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"reflect"
	"strings"
	"testing"

	"komarugram/internal/messenger/model"

	"github.com/gotd/td/tg"
)

// A widget's payload is a zlib stream; gzip, raw deflate, a page past the
// bound, or one that is not text, is a broken message: no HTML.
func TestWidgetPayload(t *testing.T) {
	pack := func(s string) []byte {
		var b bytes.Buffer
		z, _ := zlib.NewWriterLevel(&b, 9)
		z.Write([]byte(s))
		z.Close()
		return b.Bytes()
	}
	var gz bytes.Buffer
	g := gzip.NewWriter(&gz)
	g.Write([]byte("<p>hi</p>"))
	g.Close()
	for _, c := range []struct {
		name    string
		payload []byte
		want    string
	}{
		{"zlib", pack("<p>hi</p>"), "<p>hi</p>"},
		{"gzip", gz.Bytes(), ""},
		{"cut", pack("<p>hi</p>")[:6], ""},
		{"past the bound", pack(strings.Repeat("a", maxWidgetHTML+1)), ""},
		{"at the bound", pack(strings.Repeat("a", maxWidgetHTML)), strings.Repeat("a", maxWidgetHTML)},
		{"not UTF-8", pack("\xff\xfe"), ""},
		{"NUL", pack("a\x00b"), ""},
	} {
		w := convertWidget(&tg.MessageMediaWidget{Payload: c.payload, Width: 300})
		if w.HTML != c.want || w.Width != 300 {
			t.Errorf("%s: got %d bytes of HTML, want %d", c.name, len(w.HTML), len(c.want))
		}
	}
	m := &tg.MessageMediaWidget{Payload: pack("<b>x</b>"), CanQuery: true}
	m.SetChatData("state")
	m.SetPublicData("shared")
	m.SetPublicDataHash(7)
	m.SetWidgetID(9)
	got := convertWidget(m)
	want := model.Widget{HTML: "<b>x</b>", CanQuery: true, ChatData: "state", PublicData: "shared", PublicDataHash: 7, WidgetID: 9}
	if !reflect.DeepEqual(*got, want) {
		t.Fatalf("got %+v", *got)
	}
}
