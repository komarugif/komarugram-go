// SPDX-License-Identifier: Unlicense OR MIT

package opus

import (
	_ "embed"
	"encoding/binary"
	"syscall/js"
	"testing"
	"time"

	"komarugram/pkg/audio"
)

//go:embed testdata/tone.ogg
var voiceTone []byte

// The direct channel must deliver exactly the mono samples that would
// reach the mixer, including the first partial packet after a seek and
// the last packet trimmed at the Ogg granule.
func TestVoiceChannel(t *testing.T) {
	ctx := t.Context()
	s, err := Parse(voiceTone)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close(ctx)
	reader := func() *Reader {
		d, err := rt.NewDecoder(ctx)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.NewReader(ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	direct, mixed := reader(), reader()
	for _, start := range []int64{0, Rate + 123, s.Samples() - 411} {
		if err := mixed.SeekSample(start); err != nil {
			t.Fatal(err)
		}
		channel := js.Global().Get("MessageChannel").New()
		in, out := channel.Get("port1"), channel.Get("port2")
		blocks := make(chan js.Value, 1)
		callback := js.FuncOf(func(_ js.Value, args []js.Value) any { blocks <- args[0].Get("data"); return nil })
		in.Set("onmessage", callback)
		t.Cleanup(func() { in.Call("close"); callback.Release() })
		for pos := start; pos < s.Samples(); {
			next, err := direct.SendVoice(ctx, out, pos)
			if err != nil {
				t.Fatal(err)
			}
			out = js.Undefined()
			var block js.Value
			select {
			case block = <-blocks:
			case <-time.After(5 * time.Second):
				t.Fatal("no PCM from decoder")
			}
			raw := make([]byte, 2*block.Length())
			js.CopyBytesToGo(raw, js.Global().Get("Uint8Array").New(block.Get("buffer")))
			frames := make([]audio.Frame, next-pos)
			n, err := mixed.Read(frames)
			if err != nil || n != len(frames) || len(raw) != 2*n {
				t.Fatalf("at %d: %d bytes, %d frames, %v", pos, len(raw), n, err)
			}
			for i, f := range frames {
				if got := int16(binary.LittleEndian.Uint16(raw[i*2:])); got != f[0] {
					t.Fatalf("sample %d: %d, want %d", pos+int64(i), got, f[0])
				}
			}
			pos = next
		}
	}
}
