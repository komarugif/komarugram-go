// SPDX-License-Identifier: Unlicense OR MIT

package roundvideo

import (
	"image"
	"testing"
	"time"

	"komarugram/pkg/mediacodec"
)

// cameraPicture is what a camera of w×h gives of a scene whose upright square
// has a bright quarter at the top left and a blue one at the bottom right,
// when it is turned so that the scene is upright turned clockwise by turn.
func cameraPicture(w, h, turn, step int) planes {
	p := planes{width: w, height: h, yStride: w + 24, cStep: step, cStride: step*w/2 + 8}
	p.y = make([]byte, p.yStride*(h-1)+w)
	chroma := p.cStride*(h/2-1) + step*(w/2-1) + 1
	if step == 2 {
		both := make([]byte, chroma+1)
		p.cb, p.cr = both[:chroma], both[1:]
	} else {
		p.cb, p.cr = make([]byte, chroma), make([]byte, chroma)
	}
	n := min(w, h)
	// scene is the place in the upright square of a place in the picture's.
	scene := func(x, y int) (int, int) {
		x, y = x-(w-n)/2, y-(h-n)/2
		switch turn {
		case 90:
			return n - 1 - y, x
		case 180:
			return n - 1 - x, n - 1 - y
		case 270:
			return y, n - 1 - x
		}
		return x, y
	}
	for y := range h {
		for x := range w {
			u, v := scene(x, y)
			if u >= 0 && v >= 0 && u < n/2 && v < n/2 {
				p.y[y*p.yStride+x] = 200
			}
			if x%2 == 0 && y%2 == 0 {
				at := y/2*p.cStride + x/2*step
				p.cb[at], p.cr[at] = 128, 100
				if u >= n/2 && v >= n/2 && u < n && v < n {
					p.cb[at] = 220
				}
			}
		}
	}
	return p
}

func TestPicturesAreUpright(t *testing.T) {
	for _, size := range []image.Point{{640, 480}, {480, 640}, {1280, 720}, {400, 400}, {176, 144}} {
		for _, turn := range []int{0, 90, 180, 270} {
			for _, step := range []int{1, 2} {
				for _, mirror := range []bool{false, true} {
					p := cameraPicture(size.X, size.Y, turn, step)
					if !p.valid() {
						t.Fatalf("%v: not a picture", size)
					}
					dst := image.NewYCbCr(image.Rect(0, 0, Side, Side), image.YCbCrSubsampleRatio420)
					p.upright(dst, turn, mirror)
					for _, at := range []image.Point{{40, 40}, {360, 40}, {40, 360}, {360, 360}} {
						u := at.X
						if mirror {
							u = Side - 1 - u
						}
						left, top := u < Side/2, at.Y < Side/2
						c := dst.YCbCrAt(at.X, at.Y)
						if (c.Y == 200) != (left && top) || (c.Cb == 220) != (!left && !top) || c.Cr != 100 {
							t.Fatalf("%v turned by %d, step %d, mirror %v: %v at %v", size, turn, step, mirror, c, at)
						}
					}
				}
			}
		}
	}
}

func TestBrokenPicturesAreRefused(t *testing.T) {
	whole := cameraPicture(640, 480, 0, 2)
	for name, change := range map[string]func(*planes){
		"no luma":       func(p *planes) { p.y = nil },
		"short luma":    func(p *planes) { p.y = p.y[:len(p.y)-1] },
		"short chroma":  func(p *planes) { p.cr = p.cr[:len(p.cr)-1] },
		"narrow stride": func(p *planes) { p.yStride = p.width - 1 },
		"no size":       func(p *planes) { p.width = 0 },
	} {
		p := whole
		change(&p)
		if p.valid() {
			t.Errorf("%s: taken", name)
		}
	}
}

// The turns are those of a phone held upright and laid on its left side
// (screen 90), with the sensors as phones have them.
func TestUprightTurn(t *testing.T) {
	for _, c := range []struct {
		orientation, screen int
		front               bool
		want                int
	}{
		{90, 0, false, 90}, {90, 90, false, 0}, {90, 270, false, 180},
		{270, 0, true, 270}, {270, 90, true, 0}, {270, 270, true, 180},
	} {
		if got := uprightTurn(c.orientation, c.screen, c.front); got != c.want {
			t.Errorf("%+v: %d", c, got)
		}
	}
}

func TestPictureTrackLastsAsTheSound(t *testing.T) {
	config := []byte{0, 0, 0, 1, 0x67, 0x42, 0xc0, 0x1e, 1, 0, 0, 0, 1, 0x68, 0xce, 0x3c, 0x80}
	ms := time.Millisecond
	var packets []mediacodec.Packet
	for _, at := range []time.Duration{20 * ms, 53 * ms, 500 * ms, 990 * ms, 1100 * ms} {
		packets = append(packets, mediacodec.Packet{Data: []byte{0, 0, 1, 0x65, 0x88}, At: at, Key: at == 20*ms})
	}
	track, err := pictureTrack(packets, config, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var total uint64
	for _, s := range track.Samples {
		total += uint64(s.Duration)
	}
	if len(track.Samples) != 4 || total != 90000 || track.Length != total || track.Samples[0].Duration != 53*90 {
		t.Errorf("%d pictures, %d of %d ticks, the first for %d", len(track.Samples), total, track.Length, track.Samples[0].Duration)
	}
}

func BenchmarkUpright(b *testing.B) {
	p := cameraPicture(640, 480, 270, 2)
	dst := image.NewYCbCr(image.Rect(0, 0, Side, Side), image.YCbCrSubsampleRatio420)
	for b.Loop() {
		p.upright(dst, 270, true)
	}
}
