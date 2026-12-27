// SPDX-License-Identifier: Unlicense OR MIT

package mediacodec

import (
	"context"
	"errors"
	"image"
	"testing"
	"time"
)

// fakeEncoder is an encoder as the system's are: its headers come out first,
// then what was sent, delay samples late, and it takes nothing more while
// room of its samples wait to be taken from it.
type fakeEncoder struct {
	*fake
	room   int
	in     layout
	header []byte
	told   bool
}

func (f *fakeEncoder) input(wait time.Duration) (int, error) {
	if len(f.queued) >= f.room {
		return -1, nil
	}
	return f.fake.input(wait)
}

func (f *fakeEncoder) output(wait time.Duration) (output, error) {
	if !f.told && len(f.queued) > 0 && f.header != nil {
		f.told = true
		o := output{index: 99, size: len(f.header), config: true}
		f.out[o.index] = o
		return o, nil
	}
	return f.fake.output(wait)
}

func (f *fakeEncoder) data(o output) ([]byte, error) {
	if o.config {
		return f.header, nil
	}
	return f.fake.data(o)
}

func (f *fakeEncoder) takes() layout        { return f.in }
func (f *fakeEncoder) headers() []byte      { return []byte("of the format") }
func (f *fakeEncoder) tune(int, bool) error { return nil }

func TestEncodeSound(t *testing.T) {
	for _, header := range []string{"head", ""} {
		b := &fakeEncoder{fake: newFake(t, 2), room: 4}
		if header != "" {
			b.header = []byte(header)
		}
		b.make = func(at time.Duration) []byte { return []byte{byte(at / (20 * time.Millisecond))} }
		pcm := make([]int16, 10*960+1)
		for i := range pcm {
			pcm[i] = 1
		}
		f := EncoderFormat{MIME: Opus, Rate: 48000, Channels: 1}
		packets, config, err := (&Encoder{b: b, stuck: time.Second}).sound(context.Background(), f, pcm, 960, 960)
		if err != nil {
			t.Fatal(err)
		}
		// Ten units, the one sample more, and what is after the end.
		if len(packets) != 12 || len(b.sent) != 12 {
			t.Errorf("%d packets of %d units", len(packets), len(b.sent))
		}
		for i, p := range packets {
			if p.At != time.Duration(i)*20*time.Millisecond || p.Data[0] != byte(i) {
				t.Errorf("packet %d is %v at %v", i, p.Data, p.At)
			}
		}
		if last := b.sent[10]; len(last) != 1920 || last[0] != 1 || last[2] != 0 {
			t.Errorf("the last unit is not filled up with silence: % x", last[:4])
		}
		if want := map[string]string{"head": "head", "": "of the format"}[header]; string(config) != want {
			t.Errorf("headers %q, not %q", config, want)
		}
	}
}

func TestStuckEncoderEnds(t *testing.T) {
	b := &fakeEncoder{fake: newFake(t, 0), room: 4}
	b.dead = true
	e := &Encoder{b: b, stuck: 30 * time.Millisecond}
	if err := e.Send([]byte{1}, 0); !errors.Is(err, ErrStuck) {
		t.Errorf("sent: %v", err)
	}
}

// What an encoder is given is what a decoder's picture laid out so reads as.
func TestPicturesForEncoders(t *testing.T) {
	src := image.NewYCbCr(image.Rect(0, 0, 6, 4), image.YCbCrSubsampleRatio420)
	for i := range src.Y {
		src.Y[i] = byte(i)
	}
	for i := range src.Cb {
		src.Cb[i], src.Cr[i] = byte(100+i), byte(200+i)
	}
	for _, l := range []layout{
		{color: colorNV12, width: 6, height: 4, stride: 6, rows: 4},
		{color: colorNV12, width: 6, height: 4, stride: 16, rows: 8},
		{color: colorI420, width: 6, height: 4, stride: 6, rows: 4},
		{color: colorI420, width: 6, height: 4, stride: 16, rows: 8},
	} {
		data, err := l.put(nil, src)
		if err != nil {
			t.Fatal(err)
		}
		var got image.YCbCr
		if err := l.copy(&got, data); err != nil {
			t.Fatal(err)
		}
		for y := range 4 {
			for x := range 6 {
				if a, b := got.YCbCrAt(x, y), src.YCbCrAt(x, y); a != b {
					t.Fatalf("%+v: %v at %d, %d, not %v", l, a, x, y, b)
				}
			}
		}
	}
	e := &Encoder{b: &fakeEncoder{fake: newFake(t, 0), room: 4, in: layout{color: colorNV12, width: 8, height: 4, stride: 8, rows: 4}}, stuck: time.Second}
	if err := e.SendPicture(src, 0); err == nil {
		t.Error("a picture of another size is taken")
	}
}

// fakeSurface is the GPU's side of a decoder: it shows how many pictures came
// to it, until it fails.
type fakeSurface struct {
	taken  int
	fail   error
	closed bool
}

func (s *fakeSurface) take(time.Duration) error { s.taken++; return nil }
func (s *fakeSurface) render(dst *image.RGBA) error {
	dst.Pix[0] = byte(s.taken)
	return s.fail
}
func (s *fakeSurface) close() { s.closed = true }

func TestPicturesOfTheGPU(t *testing.T) {
	v, b, _ := openFake(t, 3)
	s := &fakeSurface{taken: 1}
	v.video.surface = s
	for want := range 5 {
		if i, err := v.Next(context.Background()); err != nil || i != want {
			t.Fatalf("picture %d is %d: %v", want, i, err)
		}
		if im := v.Picture(image.Pt(2, 2)); im == nil || im.Pix[0] != byte(want+1) {
			t.Fatalf("picture %d: %v", want, im)
		}
	}
	s.fail = errors.New("the GPU was reset")
	if v.PictureInto(image.NewRGBA(image.Rect(0, 0, 2, 2))) != nil || !errors.Is(v.Err(), s.fail) {
		t.Errorf("a failure is not told: %v", v.Err())
	}
	v.Close(context.Background())
	if !s.closed || !b.closed {
		t.Error("left open")
	}
}
