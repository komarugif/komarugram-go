// SPDX-License-Identifier: Unlicense OR MIT

package player

import (
	"bytes"
	"strings"
	"syscall/js"
	"testing"
)

// TestServeAnswersRanges asks for ranges of a file as a <video> does, through
// the service worker. It runs in a browser, from test.html (docs/BUILD_WEB.md).
func TestServeAnswersRanges(t *testing.T) {
	if !js.Global().Get("navigator").Get("serviceWorker").Truthy() {
		t.Skip("no service workers here")
	}
	const part = 1 << 20
	content := make([]byte, 2*part+100)
	for i := range content {
		content[i] = byte(i * 7 >> 3)
	}
	s, err := Serve("video.webm", bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	get := func(ask string) (js.Value, []byte) {
		t.Helper()
		response, err := await(js.Global().Call("fetch", s.URL(), map[string]any{"headers": map[string]any{"Range": ask}}))
		if err != nil {
			t.Fatal(err)
		}
		buffer, err := await(response.Call("arrayBuffer"))
		if err != nil {
			t.Fatal(err)
		}
		array := js.Global().Get("Uint8Array").New(buffer)
		body := make([]byte, array.Length())
		js.CopyBytesToGo(body, array)
		return response, body
	}
	for _, c := range []struct {
		ask, says  string
		start, end int
	}{
		{"bytes=0-", "bytes 0-1048575/2097252", 0, part},
		{"bytes=10-19", "bytes 10-19/2097252", 10, 20},
		{"bytes=1048570-", "bytes 1048570-1048575/2097252", part - 6, part},
		{"bytes=2097152-", "bytes 2097152-2097251/2097252", 2 * part, len(content)},
	} {
		response, body := get(c.ask)
		headers := response.Get("headers")
		if got := headers.Call("get", "Content-Range").String(); response.Get("status").Int() != 206 || got != c.says {
			t.Errorf("%s: %d, %s", c.ask, response.Get("status").Int(), got)
		}
		if got := headers.Call("get", "Content-Type").String(); !strings.HasPrefix(got, "video/webm") {
			t.Errorf("%s: the type is %s", c.ask, got)
		}
		if !bytes.Equal(body, content[c.start:c.end]) {
			t.Errorf("%s: %d bytes, not those of the file", c.ask, len(body))
		}
	}
	if response, _ := get("bytes=9000000-"); response.Get("status").Int() != 416 {
		t.Errorf("past the end: %d", response.Get("status").Int())
	}
	_ = s.Close()
	if response, _ := get("bytes=0-"); response.Get("status").Int() != 404 {
		t.Errorf("closed: %d", response.Get("status").Int())
	}
}
