// SPDX-License-Identifier: Unlicense OR MIT

package vp8

import (
	"context"
	"image"
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

// scene is picture n of a camera: shapes with an edge and a texture, moving.
func scene(size image.Point, n int) *image.YCbCr {
	p := image.NewYCbCr(image.Rectangle{Max: size}, image.YCbCrSubsampleRatio420)
	for y := range size.Y {
		for x := range size.X {
			v := 90 + 40*math.Sin(float64(x+3*n)/37)*math.Cos(float64(y)/29)
			if dx, dy := x-size.X/2-4*(n%30), y-size.Y/2; dx*dx+dy*dy < size.Y*size.Y/16 {
				v = 170 + float64((x*7+y*13)%23)
			}
			p.Y[y*p.YStride+x] = byte(v)
		}
	}
	for i := range p.Cb {
		p.Cb[i], p.Cr[i] = byte(110+i%p.CStride*30/p.CStride), 140
	}
	return p
}

// away is the mean difference of the two pictures' light.
func away(a, b *image.YCbCr) float64 {
	sum := 0.
	for y := range a.Rect.Dy() {
		for x := range a.Rect.Dx() {
			sum += math.Abs(float64(a.Y[y*a.YStride+x]) - float64(b.Y[y*b.YStride+x]))
		}
	}
	return sum / float64(a.Rect.Dx()*a.Rect.Dy())
}

func encoder(tb testing.TB, size image.Point, kbps int) *Encoder {
	tb.Helper()
	e, err := NewEncoder(context.Background(), size, kbps)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { e.Close(context.Background()) })
	return e
}

func decoder(tb testing.TB) *Decoder {
	tb.Helper()
	d, err := NewDecoder(context.Background())
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { d.Close(context.Background()) })
	return d
}

const tick = time.Second / 24

func TestPicturesOfACall(t *testing.T) {
	ctx := context.Background()
	size := image.Pt(320, 240)
	e, d := encoder(t, size, 400), decoder(t)
	bytes := 0
	for n := range 72 {
		p := scene(size, n)
		// Asked for a second time in the middle, as the other side lost one.
		frame, key, err := e.Encode(ctx, p, time.Duration(n)*tick, tick, n == 40)
		if err != nil {
			t.Fatal(err)
		}
		if key != (n == 0 || n == 40) {
			t.Errorf("frame %d: a key frame is %v", n, key)
		}
		if frame == nil {
			continue
		}
		bytes += len(frame)
		got, err := d.Decode(ctx, frame)
		if err != nil || got == nil || got.Rect.Size() != size {
			t.Fatalf("frame %d: %v, %v", n, got, err)
		}
		if diff := away(p, got); diff > 9 {
			t.Errorf("frame %d is away by %.1f", n, diff)
		}
	}
	if kbps := bytes * 8 / 3 / 1000; kbps < 100 || kbps > 700 {
		t.Errorf("%d kbit/s, not 400", kbps)
	}
}

func TestBitrateFollows(t *testing.T) {
	ctx := context.Background()
	size := image.Pt(320, 240)
	e := encoder(t, size, 800)
	sizes := [2]int{}
	for n := range 144 {
		if n == 72 {
			if err := e.SetBitrate(ctx, 100); err != nil {
				t.Fatal(err)
			}
		}
		p := scene(size, n)
		for i := range p.Y {
			p.Y[i] += byte(rand.IntN(24))
		}
		frame, _, err := e.Encode(ctx, p, time.Duration(n)*tick, tick, false)
		if err != nil {
			t.Fatal(err)
		}
		if n%72 > 23 {
			sizes[n/72] += len(frame)
		}
	}
	if sizes[1]*3 > sizes[0] {
		t.Errorf("%d bytes at 800 kbit/s, and %d at 100", sizes[0], sizes[1])
	}
}

// After a frame that is lost nothing shows until a key frame, whose size may
// be another.
func TestLostFrame(t *testing.T) {
	ctx := context.Background()
	d := decoder(t)
	for _, size := range []image.Point{{320, 240}, {640, 480}, {160, 120}} {
		e := encoder(t, size, 400)
		for n := range 4 {
			frame, _, err := e.Encode(ctx, scene(size, n), time.Duration(n)*tick, tick, false)
			if err != nil {
				t.Fatal(err)
			}
			if n == 2 {
				d.Lose()
			}
			got, err := d.Decode(ctx, frame)
			if err != nil {
				t.Fatal(err)
			}
			if (got != nil) != (n < 2) || d.Waiting() != (n >= 2) {
				t.Errorf("%v, frame %d: %v, waiting %v", size, n, got != nil, d.Waiting())
			}
			if got != nil && got.Rect.Size() != size {
				t.Errorf("%v comes as %v", size, got.Rect.Size())
			}
		}
	}
}

// Whatever a stranger sends, the frames after it decode.
func TestGarbage(t *testing.T) {
	ctx := context.Background()
	size := image.Pt(160, 120)
	e, d := encoder(t, size, 300), decoder(t)
	good, _, err := e.Encode(ctx, scene(size, 0), 0, tick, true)
	if err != nil {
		t.Fatal(err)
	}
	for n := range 400 {
		var junk []byte
		switch n % 3 {
		case 0:
			junk = make([]byte, rand.IntN(3000))
			for i := range junk {
				junk[i] = byte(rand.Uint32())
			}
		case 1:
			junk = append([]byte(nil), good[:1+rand.IntN(len(good)-1)]...)
		default:
			junk = append([]byte(nil), good...)
			for range 1 + rand.IntN(20) {
				junk[rand.IntN(len(junk))] = byte(rand.Uint32())
			}
		}
		_, _ = d.Decode(ctx, junk)
	}
	if got, err := d.Decode(ctx, good); err != nil || got == nil || got.Rect.Size() != size {
		t.Errorf("after it: %v", err)
	}
	// A key frame that tells a size nobody sends.
	huge := append([]byte(nil), good...)
	huge[6], huge[7], huge[8], huge[9] = 0xff, 0x3f, 0xff, 0x3f
	if got, err := d.Decode(ctx, huge); err == nil || got != nil {
		t.Error("a picture of 16383x16383 is taken")
	}
}

func BenchmarkCall(b *testing.B) {
	ctx := context.Background()
	size := image.Pt(640, 480)
	e, d := encoder(b, size, 1000), decoder(b)
	var scenes []*image.YCbCr
	for n := range 30 {
		p := scene(size, n)
		for i := range p.Y {
			p.Y[i] += byte(rand.IntN(6))
		}
		scenes = append(scenes, p)
	}
	var encoding, decoding time.Duration
	n := 0
	for b.Loop() {
		start := time.Now()
		frame, _, err := e.Encode(ctx, scenes[n%30], time.Duration(n)*tick, tick, false)
		if err != nil {
			b.Fatal(err)
		}
		middle := time.Now()
		if frame != nil {
			if _, err := d.Decode(ctx, frame); err != nil {
				b.Fatal(err)
			}
		}
		encoding, decoding = encoding+middle.Sub(start), decoding+time.Since(middle)
		n++
	}
	b.ReportMetric(float64(encoding.Microseconds())/float64(n)/1000, "ms/encode")
	b.ReportMetric(float64(decoding.Microseconds())/float64(n)/1000, "ms/decode")
}
