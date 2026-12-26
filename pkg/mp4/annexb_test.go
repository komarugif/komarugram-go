// SPDX-License-Identifier: Unlicense OR MIT

package mp4

import (
	"bytes"
	"testing"
)

func TestAnnexB(t *testing.T) {
	sps, pps := []byte{0x67, 0x42, 0xc0, 0x1e, 0xd9}, []byte{0x68, 0xce, 0x3c, 0x80}
	stream := bytes.Join([][]byte{nil, sps, pps}, []byte{0, 0, 0, 1})
	record, err := AVCConfig(stream)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]byte{1, 0x42, 0xc0, 0x1e, 0xff, 0xe1, 0, 5}, sps...)
	want = append(append(want, 1, 0, 4), pps...)
	if !bytes.Equal(record, want) {
		t.Errorf("% x, not % x", record, want)
	}
	if format, ok := ReadAVCFormat(record); !ok || format.Chroma != 1 || format.Depth != 8 {
		t.Errorf("read back as %+v, %v", format, ok)
	}
	// Start codes of three bytes and four, a set before the picture, and a
	// slice that holds zeros.
	picture := append(append([]byte{}, stream...), 0, 0, 1, 0x65, 0, 0, 3, 7, 0, 0, 0, 1, 0x41, 9)
	if got := AVCSample(picture); !bytes.Equal(got, []byte{0, 0, 0, 5, 0x65, 0, 0, 3, 7, 0, 0, 0, 2, 0x41, 9}) {
		t.Errorf("sample % x", got)
	}
	for _, broken := range [][]byte{nil, {0, 0, 1}, sps, stream[:9]} {
		if _, err := AVCConfig(broken); err == nil {
			t.Errorf("% x: taken", broken)
		}
	}
}
