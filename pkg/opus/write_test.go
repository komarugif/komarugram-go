// SPDX-License-Identifier: Unlicense OR MIT

package opus

import (
	"bytes"
	"encoding/binary"
	"os"
	"slices"
	"testing"

	"komarugram/pkg/audio"
)

func TestWriteOGG(t *testing.T) {
	data, err := os.ReadFile("testdata/tone.ogg")
	if err != nil {
		t.Fatal(err)
	}
	want, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	// Enough for several pages, and a packet whose length is in more than
	// one byte.
	var packets [][]byte
	for len(packets) < 300 {
		packets = append(packets, want.packets...)
	}
	packets[7] = append(bytes.Clone(packets[7]), make([]byte, 510)...)
	var all int64
	for _, p := range packets {
		all += int64(samples(p))
	}
	length := all - want.preSkip - 100
	var out bytes.Buffer
	if err := WriteOGG(&out, Head(1, int(want.preSkip), Rate), packets, length); err != nil {
		t.Fatal(err)
	}
	got, err := Parse(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if got.preSkip != want.preSkip || got.Samples() != length || len(got.packets) != len(packets) {
		t.Fatalf("%d packets of %d samples, not %d of %d", len(got.packets), got.Samples(), len(packets), length)
	}
	for i, p := range got.packets {
		if !bytes.Equal(p, packets[i]) {
			t.Fatalf("packet %d changed", i)
		}
	}
}

// The checksum of a page an encoder wrote is what is computed here.
func TestOGGChecksum(t *testing.T) {
	data, err := os.ReadFile("testdata/tone.ogg")
	if err != nil {
		t.Fatal(err)
	}
	size := 27 + int(data[26])
	for _, n := range data[27:size] {
		size += int(n)
	}
	page := bytes.Clone(data[:size])
	want := binary.LittleEndian.Uint32(page[22:])
	clear(page[22:26])
	if got := oggChecksum(page); got != want {
		t.Fatalf("%08x, not %08x", got, want)
	}
}

// A stream of packets kept in an MP4 plays as the file they came from.
func TestTimedStream(t *testing.T) {
	data, err := os.ReadFile("testdata/tone.ogg")
	if err != nil {
		t.Fatal(err)
	}
	want, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := NewTimedStream(Head(1, int(want.preSkip), Rate), want.starts, func(i int, _ []byte) ([]byte, error) { return want.packets[i], nil })
	if err != nil {
		t.Fatal(err)
	}
	all := func(s *Stream) []audio.Frame {
		rt, err := NewRuntime(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer rt.Close(t.Context())
		d, err := rt.NewDecoder(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.NewReader(t.Context(), d)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]audio.Frame, s.Samples())
		if _, err := r.Read(out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	a, b := all(want), all(got)
	if len(b) < len(a) || !slices.Equal(a, b[:len(a)]) {
		t.Fatalf("%d samples that differ from the %d of the file", len(b), len(a))
	}
}
