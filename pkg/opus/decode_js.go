// SPDX-License-Identifier: Unlicense OR MIT

package opus

import (
	"context"
	"errors"
	"sort"
	"syscall/js"
	"time"
)

func (d *Decoder) decodePacket(ctx context.Context, packet []byte) ([]byte, error) {
	return d.module.PCM(ctx, "opus", d.handle, packet, d.in, d.out, maxSamples, 1)
}

// SendVoice sends about 120 ms of a parsed Ogg stream to the worklet.
// A fresh port starts a seek, including the decoder's pre-roll. Later
// batches begin exactly at the packet boundary returned by this one.
// Only the compressed packets pass through the page.
func (r *Reader) SendVoice(ctx context.Context, port js.Value, pos int64) (int64, error) {
	s, d := r.stream, r.decoder
	target := pos + s.preSkip
	from := target
	if port.Truthy() {
		from = max(0, target-preRoll)
	}
	first := sort.Search(s.count(), func(i int) bool { return s.starts[i+1] > from })
	end := first
	var packets []any
	for end < s.count() && s.starts[end] < target+Rate*120/1000 {
		b, err := s.packet(end, nil)
		if err != nil {
			return pos, err
		}
		if len(b) == 0 || len(b) > maxPacket || s.starts[end+1] <= s.starts[end] {
			return pos, ErrFormat
		}
		a := js.Global().Get("Uint8Array").New(len(b))
		js.CopyBytesToJS(a, b)
		packets = append(packets, a)
		end++
	}
	next := min(s.length, s.starts[end]-s.preSkip)
	if next <= pos {
		return pos, errors.New("opus: empty voice batch")
	}
	started := time.Now()
	_, err := d.module.Request(ctx, "voice", d.handle, d.in, d.out, maxSamples, packets, target-s.starts[first], next-pos, port)
	if err != nil {
		return pos, err
	}
	return next, d.runtime.sandbox.Check(ctx, d.module, started)
}
