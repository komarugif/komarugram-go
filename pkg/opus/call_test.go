// SPDX-License-Identifier: Unlicense OR MIT

package opus

import (
	"context"
	"math"
	"math/rand/v2"
	"testing"
)

func newCall(tb testing.TB) *Call {
	tb.Helper()
	c, err := NewCall(context.Background(), 32000)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { c.Close(context.Background()) })
	return c
}

// hum is frame n of a sound of 300 Hz.
func hum(n int) []int16 {
	pcm := make([]int16, CallFrame)
	for i := range pcm {
		pcm[i] = int16(8000 * math.Sin(2*math.Pi*300*float64(n*CallFrame+i)/Rate))
	}
	return pcm
}

func loudness(pcm []int16) float64 {
	sum := 0.
	for _, s := range pcm {
		sum += float64(s) * float64(s)
	}
	return math.Sqrt(sum / float64(max(len(pcm), 1)))
}

// speak is frame n of a sound like a voice: a pitch that moves, its overtones,
// and syllables.
func speak(n int) []int16 {
	pcm := make([]int16, CallFrame)
	for i := range pcm {
		at := float64(n*CallFrame+i) / Rate
		v := 0.
		for h := 1.; h < 20; h++ {
			v += math.Sin(2*math.Pi*h*(140*at+2*math.Sin(3*at))) / h
		}
		pcm[i] = int16(4000 * v * (0.6 + 0.4*math.Sin(20*at)))
	}
	return pcm
}

func encode(t *testing.T, sound func(int) []int16, frames int) [][]byte {
	t.Helper()
	c := newCall(t)
	var packets [][]byte
	size := 0
	for n := range frames {
		p, err := c.Encode(context.Background(), sound(n))
		if err != nil {
			t.Fatal(err)
		}
		size += len(p)
		packets = append(packets, p)
	}
	if rate := size * 8 * 50 / frames; rate < 8000 || rate > 48000 {
		t.Errorf("%d bits a second", rate)
	}
	return packets
}

func TestCallSound(t *testing.T) {
	c := newCall(t)
	var all []int16
	for _, p := range encode(t, hum, 100) {
		pcm, err := c.Decode(context.Background(), p)
		if err != nil || len(pcm) != CallFrame {
			t.Fatalf("%d samples, %v", len(pcm), err)
		}
		all = append(all, pcm...)
	}
	all = all[Rate/2:]
	if f, l := frequency(all), loudness(all); math.Abs(f-300) > 5 || l < 5000 || l > 6300 {
		t.Errorf("a sound of %.0f Hz as loud as %.0f", f, l)
	}
}

// Of a call's packets one in ten is lost, and the sound goes on over it, both
// where the next packet has its copy and where that has not come.
func TestCallSoundOverLosses(t *testing.T) {
	ctx := context.Background()
	whole, lossy := newCall(t), newCall(t)
	packets := encode(t, speak, 200)
	var want, got float64
	for n, p := range packets {
		pcm, err := whole.Decode(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		full := loudness(pcm)
		lost := true
		switch {
		case n%20 == 10:
			pcm, err = lossy.Lost(ctx, packets[n+1], CallFrame)
		case n%20 == 19:
			pcm, err = lossy.Lost(ctx, nil, CallFrame)
		default:
			pcm, err = lossy.Decode(ctx, p)
			lost = false
		}
		if err != nil || len(pcm) != CallFrame {
			t.Fatalf("packet %d: %d samples, %v", n, len(pcm), err)
		}
		if lost {
			want += full
			got += loudness(pcm)
		}
	}
	if got < want*.6 || got > want*1.4 {
		t.Errorf("the sound made up is %.2f as loud as the lost", got/want)
	}
}

// What a stranger sends breaks nothing: the packets after it decode.
func TestCallTakesGarbage(t *testing.T) {
	ctx := context.Background()
	c := newCall(t)
	for range 300 {
		junk := make([]byte, 1+rand.IntN(1400))
		for i := range junk {
			junk[i] = byte(rand.Uint32())
		}
		_, _ = c.Decode(ctx, junk)
		_, _ = c.Lost(ctx, junk, CallFrame)
	}
	if _, err := c.Decode(ctx, nil); err == nil {
		t.Error("nothing is a packet")
	}
	if _, err := c.Encode(ctx, make([]int16, 7)); err == nil {
		t.Error("a frame of 7 samples is taken")
	}
	p, err := c.Encode(ctx, hum(0))
	if err != nil {
		t.Fatal(err)
	}
	if pcm, err := c.Decode(ctx, p); err != nil || len(pcm) != CallFrame {
		t.Errorf("after it: %d samples, %v", len(pcm), err)
	}
}

func BenchmarkCall(b *testing.B) {
	ctx := context.Background()
	c := newCall(b)
	pcm := hum(3)
	for b.Loop() {
		p, err := c.Encode(ctx, pcm)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := c.Decode(ctx, p); err != nil {
			b.Fatal(err)
		}
	}
}
