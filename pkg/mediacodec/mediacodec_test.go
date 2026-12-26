// SPDX-License-Identifier: Unlicense OR MIT

package mediacodec

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"os"
	"testing"
	"time"

	"komarugram/pkg/audio"
	"komarugram/pkg/mp4"
	"komarugram/pkg/resample"
)

// openFake plays assets/video.mp4 with a decoder that keeps delay samples,
// whose pictures are of one luma each, of their time.
func openFake(t *testing.T, delay int) (*File, *fake, *mp4.File) {
	t.Helper()
	data, err := os.ReadFile("../../assets/video.mp4")
	if err != nil {
		t.Fatal(err)
	}
	file, err := mp4.Demux(data)
	if err != nil {
		t.Fatal(err)
	}
	sets, err := readAVCConfig(file.Config)
	if err != nil {
		t.Fatal(err)
	}
	b := newFake(t, delay)
	b.layout = layout{color: colorNV12, width: 4, height: 4, stride: 4, rows: 4}
	b.make = func(at time.Duration) []byte { return bytes.Repeat([]byte{luma(at)}, 24) }
	v, err := startFile(context.Background(), track{
		format:   VideoFormat{MIME: H264, Width: file.Width, Height: file.Height},
		duration: file.Duration, times: file.Times, at: file.SampleTime, key: file.Keyframe, read: file.Sample, bitstream: sets.annexB,
	}, resample.Colors{}, &Video{s: newStream(b)})
	if err != nil {
		t.Fatal(err)
	}
	return v, b, file
}

func luma(at time.Duration) byte { return byte(at / time.Millisecond) }

func TestFilePlaysInOrderAndLoops(t *testing.T) {
	for _, delay := range []int{3, 5} {
		v, b, file := openFake(t, delay)
		for turn := range 2 {
			for want := range file.Len() {
				i, err := v.Next(context.Background())
				if err != nil || i != want {
					t.Fatalf("delay %d, loop %d: picture %d is %d: %v", delay, turn, want, i, err)
				}
				if got := v.picture.Y[0]; got != luma(v.Time(i).Truncate(time.Microsecond)) {
					t.Fatalf("delay %d, loop %d: picture %d is another's", delay, turn, i)
				}
			}
		}
		if !bytes.HasPrefix(b.sent[0], []byte{0, 0, 0, 1, 0x67}) {
			t.Errorf("the loop starts without its parameter set: % x", b.sent[0][:8])
		}
		v.Close(context.Background())
		if !b.closed {
			t.Error("the decoder is left open")
		}
	}
}

func TestFileSeeks(t *testing.T) {
	v, b, file := openFake(t, 3)
	defer v.Close(context.Background())
	for _, at := range []time.Duration{file.Duration, 0, file.Duration / 2, file.Duration / 3, time.Millisecond} {
		k, err := v.Seek(context.Background(), at)
		if err != nil || !file.Keyframe(k) || v.Time(k) > at {
			t.Fatalf("to %v: picture %d at %v: %v", at, k, v.Time(k), err)
		}
		for want := k; want < min(k+4, file.Len()); want++ {
			if i, err := v.Next(context.Background()); err != nil || i != want {
				t.Fatalf("to %v: picture %d is %d: %v", at, want, i, err)
			}
		}
		if !bytes.HasPrefix(b.sent[0], []byte{0, 0, 0, 1, 0x67}) {
			t.Errorf("to %v: goes on without a parameter set", at)
		}
	}
}

func TestDecoderFailures(t *testing.T) {
	v, b, _ := openFake(t, 3)
	b.fail = errors.New("the media server died")
	if _, err := v.Next(context.Background()); err != nil {
		t.Errorf("the first picture, decoded already, is not given: %v", err)
	}
	if _, err := v.Next(context.Background()); !errors.Is(err, b.fail) {
		t.Errorf("a failed decoder gave %v", err)
	}
	v, b, _ = openFake(t, 3)
	b.dead, v.video.s.stuck = true, 30*time.Millisecond
	v.Next(context.Background())
	for range 6 {
		if _, err := v.Next(context.Background()); errors.Is(err, ErrStuck) {
			return
		}
	}
	t.Error("a decoder that does nothing is waited for")
}

func TestLayouts(t *testing.T) {
	const w, h = 5, 3
	want := func(x, y, plane int) byte { return byte(1 + plane*80 + y*16 + x) }
	for _, l := range []layout{
		{color: colorNV12, width: w, height: h, stride: 6, rows: 4},
		{color: colorNV12, width: w, height: h, stride: 16, rows: 16, left: 2, top: 4},
		{color: colorNV12Qcom, width: w, height: h, stride: 128, rows: 32},
		{color: colorI420, width: w, height: h, stride: 6, rows: 4},
		{color: colorI420, width: w, height: h, stride: 16, rows: 16, left: 2, top: 4},
	} {
		data := make([]byte, l.stride*l.rows*3/2)
		for y := range h {
			for x := range w {
				data[(l.top+y)*l.stride+l.left+x] = want(x, y, 0)
			}
		}
		for y := range 2 {
			for x := range 3 {
				cx, cy := l.left/2+x, l.top/2+y
				if l.color == colorI420 {
					data[l.stride*l.rows+cy*l.stride/2+cx] = want(x, y, 1)
					data[l.stride*l.rows*5/4+cy*l.stride/2+cx] = want(x, y, 2)
				} else {
					data[l.stride*l.rows+cy*l.stride+2*cx] = want(x, y, 1)
					data[l.stride*l.rows+cy*l.stride+2*cx+1] = want(x, y, 2)
				}
			}
		}
		var got image.YCbCr
		if err := l.copy(&got, data); err != nil {
			t.Errorf("%+v: %v", l, err)
			continue
		}
		for y := range h {
			for x := range w {
				c := got.YCbCrAt(x, y)
				if c.Y != want(x, y, 0) || c.Cb != want(x/2, y/2, 1) || c.Cr != want(x/2, y/2, 2) {
					t.Fatalf("%+v: at %d,%d: %v", l, x, y, c)
				}
			}
		}
		// A buffer that ends early, and sizes that make no sense.
		for n := range len(data) {
			_ = l.copy(&got, data[:n])
		}
		for _, bad := range []layout{{color: l.color}, {color: l.color, width: 1 << 30, height: 1 << 30, stride: 1 << 30, rows: 1 << 30}, {color: l.color, width: w, height: h, stride: 1, rows: 1}, {color: l.color, width: w, height: h, stride: 8, rows: 4, left: -2}} {
			if bad.copy(&got, data) == nil {
				t.Errorf("%+v is taken", bad)
			}
		}
	}
	if err := (layout{color: 0x7fa30c03, width: 2, height: 2, stride: 2, rows: 2}).copy(new(image.YCbCr), make([]byte, 6)); !errors.Is(err, ErrUnsupported) {
		t.Errorf("a tiled picture: %v", err)
	}
}

// soundFake is the sound of tone.m4a from a decoder whose samples are their
// own places in the track.
func soundFake(t *testing.T, delay int) (*Sound, *fake) {
	t.Helper()
	data, err := os.ReadFile("../mp4/testdata/tone.m4a")
	if err != nil {
		t.Fatal(err)
	}
	track, err := mp4.DemuxAudioAt(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	b := newFake(t, delay)
	b.rate, b.channels = int(track.Rate), 1
	b.make = func(at time.Duration) []byte {
		first := (at.Microseconds()*int64(track.Rate) + 500_000) / 1_000_000
		var pcm []byte
		for i := range int64(1024) {
			pcm = binary.LittleEndian.AppendUint16(pcm, uint16((first+i)%30000))
		}
		return pcm
	}
	s, err := startSound(track, &Audio{s: newStream(b)})
	if err != nil {
		t.Fatal(err)
	}
	return s, b
}

func TestSoundPlaysFromAnywhere(t *testing.T) {
	for _, delay := range []int{0, 3} {
		s, b := soundFake(t, delay)
		out := make([]audio.Frame, 700)
		check := func(pos int64) int64 {
			t.Helper()
			for {
				n, err := s.Read(out)
				if errors.Is(err, io.EOF) {
					return pos
				}
				if err != nil {
					t.Fatal(err)
				}
				for i, f := range out[:n] {
					if want := int16((pos + int64(i)) % 30000); int16(f[0]) != want {
						t.Fatalf("delay %d: sample %d is that of %v", delay, pos+int64(i), f[0])
					}
				}
				pos += int64(n)
			}
		}
		if end := check(0); end != s.Frames() {
			t.Errorf("delay %d: %d samples of %d", delay, end, s.Frames())
		}
		for _, pos := range []int64{0, 1, 1023, 1024, 5000, s.Frames() - 1} {
			if err := s.SeekSample(pos); err != nil || s.Position() != pos {
				t.Fatal(err)
			}
			if end := check(pos); end != s.Frames() {
				t.Errorf("delay %d: from %d, ends at %d of %d", delay, pos, end, s.Frames())
			}
		}
		s.Close()
		if !b.closed {
			t.Error("the decoder is left open")
		}
	}
}

func TestDecodeFrameByFrame(t *testing.T) {
	b := newFake(t, 0)
	b.layout = layout{color: colorI420, width: 2, height: 2, stride: 2, rows: 2}
	b.make = func(at time.Duration) []byte { return bytes.Repeat([]byte{byte(at / time.Millisecond)}, 6) }
	v := &Video{s: newStream(b)}
	for i := range 20 {
		picture, err := v.Decode([]byte{1}, time.Duration(i)*time.Millisecond)
		if err != nil || picture.Y[0] != byte(i) {
			t.Fatalf("frame %d: %v", i, err)
		}
	}
	defer lags.Store(false)
	b.delay, v.s.stuck = 2, 20*time.Millisecond
	if _, err := v.Decode([]byte{1}, time.Second); !errors.Is(err, ErrLags) {
		t.Errorf("a decoder that wants more: %v", err)
	}
	if _, err := OpenFrames(100, 100, 0); !errors.Is(err, ErrUnsupported) {
		t.Errorf("another sticker is given to it: %v", err)
	}
}

// A decoder gets HEVC with start codes in place of the lengths, all three of
// its parameter sets first.
func TestHEVCBitstream(t *testing.T) {
	data, err := os.ReadFile("../mp4/testdata/hevc.mp4")
	if err != nil {
		t.Fatal(err)
	}
	file, err := mp4.Demux(data)
	if err != nil {
		t.Fatal(err)
	}
	sets, err := readHEVCConfig(file.Config)
	if err != nil {
		t.Fatal(err)
	}
	types := func(stream []byte) (out []byte) {
		for _, unit := range bytes.Split(stream, startCode)[1:] {
			out = append(out, unit[0]>>1)
		}
		return out
	}
	// VPS, SPS and PPS.
	if len(sets.csd) != 1 || !bytes.HasPrefix(types(sets.csd[0]), []byte{32, 33, 34}) {
		t.Errorf("the sets are of types %v", types(sets.csd[0]))
	}
	for i, s := range file.Samples {
		out, err := sets.annexB(s.Data, i == 0)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if !bytes.HasPrefix(out, sets.csd[0]) {
				t.Error("the stream starts without its sets")
			}
			out = out[len(sets.csd[0]):]
		}
		if len(out) != len(s.Data) {
			t.Errorf("sample %d is of %d bytes, was of %d", i, len(out), len(s.Data))
		}
	}
	for n := range len(file.Config) {
		if _, err := readHEVCConfig(file.Config[:n]); err == nil {
			t.Fatalf("a record cut at %d is read", n)
		}
	}
}

func TestHDRIsLeftToPlayers(t *testing.T) {
	data, err := os.ReadFile("../mp4/testdata/hevc-hlg.mp4")
	if err != nil {
		t.Fatal(err)
	}
	file, err := mp4.Demux(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenMP4(context.Background(), file); !errors.Is(err, ErrUnsupported) {
		t.Errorf("HDR: %v", err)
	}
	if _, err := readHEVCConfig(file.Config); err != nil {
		t.Errorf("its 10 bits alone are no reason: %v", err)
	}
}

func TestLayoutOf10Bits(t *testing.T) {
	const w, h = 5, 3
	l := layout{color: colorP010, width: w, height: h, stride: 20, rows: 8, left: 2, top: 2}
	data := make([]byte, l.stride*(l.rows+l.rows/2))
	put := func(x, y int, v byte) { data[y*l.stride+2*x], data[y*l.stride+2*x+1] = 0xc0, v }
	for y := range h {
		for x := range w {
			put(l.left+x, l.top+y, byte(16*y+x+1))
		}
	}
	for y := range (h + 1) / 2 {
		for x := range (w + 1) / 2 {
			put(l.left+2*x, l.rows+l.top/2+y, byte(100+10*y+x))
			put(l.left+2*x+1, l.rows+l.top/2+y, byte(200+10*y+x))
		}
	}
	var got image.YCbCr
	if err := l.copy(&got, data); err != nil {
		t.Fatal(err)
	}
	for y := range h {
		for x := range w {
			c, o := got.YCbCrAt(x, y), got.COffset(x, y)
			if c.Y != byte(16*y+x+1) || got.Cb[o] != byte(100+10*(y/2)+x/2) || got.Cr[o] != byte(200+10*(y/2)+x/2) {
				t.Fatalf("at %d,%d: %v", x, y, c)
			}
		}
	}
	for n := range len(data) {
		l.copy(&got, data[:n]) // Must not panic.
	}
	l.stride = 12
	if l.copy(&got, data) == nil {
		t.Error("rows shorter than the picture are read")
	}
}

// Codecs are made one at a time, and one the system never finishes making
// does not hold the others for ever.
func TestTurns(t *testing.T) {
	q := newTurns()
	if !q.enter(0) && !q.enter(time.Minute) {
		t.Fatal("no turn where nobody is before")
	}
	if q.enter(time.Millisecond) {
		t.Fatal("two at a time")
	}
	came := make(chan bool)
	go func() { came <- q.enter(time.Minute) }()
	q.leave()
	if !<-came {
		t.Fatal("no turn after the one before left")
	}
}
