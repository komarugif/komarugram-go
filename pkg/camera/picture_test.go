// SPDX-License-Identifier: Unlicense OR MIT

package camera

import (
	"image"
	"testing"
	"time"
)

// cameraPicture is what a camera of w×h gives of a scene whose upright square
// has a bright quarter at the top left and a blue one at the bottom right,
// when it is turned so that the scene is upright turned clockwise by turn.
func cameraPicture(w, h, turn, step int) Planes {
	p := Planes{width: w, height: h, yStride: w + 24, cStep: step, cStride: step*w/2 + 8}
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

const Side = 400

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
					p.Upright(dst, turn, mirror)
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

// A picture of another shape than the camera's has the middle of it, unstretched.
func TestPicturesOfAnyShape(t *testing.T) {
	const w, h = 640, 480
	p := Planes{width: w, height: h, yStride: w, cStep: 1, cStride: w / 2, y: make([]byte, w*h), cb: make([]byte, w*h/4), cr: make([]byte, w*h/4)}
	// A disc in the middle, 200 across.
	for y := range h {
		for x := range w {
			if dx, dy := x-w/2, y-h/2; dx*dx+dy*dy < 100*100 {
				p.y[y*w+x] = 200
			}
		}
	}
	for _, size := range []image.Point{{640, 480}, {480, 640}, {320, 240}, {640, 360}, {400, 400}, {240, 320}} {
		for _, turn := range []int{0, 90, 180, 270} {
			dst := image.NewYCbCr(image.Rectangle{Max: size}, image.YCbCrSubsampleRatio420)
			p.Upright(dst, turn, false)
			across, down := 0, 0
			for x := range size.X {
				if dst.Y[size.Y/2*dst.YStride+x] > 100 {
					across++
				}
			}
			for y := range size.Y {
				if dst.Y[y*dst.YStride+size.X/2] > 100 {
					down++
				}
			}
			if d := across - down; across < 50 || d < -3 || d > 3 {
				t.Errorf("%v turned by %d: the disc is %d by %d", size, turn, across, down)
			}
		}
	}
}

func TestBrokenPicturesAreRefused(t *testing.T) {
	whole := cameraPicture(640, 480, 0, 2)
	for name, change := range map[string]func(*Planes){
		"no luma":       func(p *Planes) { p.y = nil },
		"short luma":    func(p *Planes) { p.y = p.y[:len(p.y)-1] },
		"short chroma":  func(p *Planes) { p.cr = p.cr[:len(p.cr)-1] },
		"narrow stride": func(p *Planes) { p.yStride = p.width - 1 },
		"no size":       func(p *Planes) { p.width = 0 },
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

func BenchmarkUpright(b *testing.B) {
	p := cameraPicture(640, 480, 270, 2)
	dst := image.NewYCbCr(image.Rect(0, 0, Side, Side), image.YCbCrSubsampleRatio420)
	for b.Loop() {
		p.Upright(dst, 270, true)
	}
}

func TestPace(t *testing.T) {
	for _, c := range []struct{ rate, least, most int }{{15, 15, 15}, {24, 24, 24}, {25, 23, 25}, {30, 23, 25}, {60, 23, 25}} {
		var p pace
		count := 0
		for i := range 10 * c.rate {
			// From a clock that runs since the device started, with a jitter.
			at := time.Hour + time.Duration(i)*time.Second/time.Duration(c.rate) + time.Duration(i%3)*time.Millisecond
			if p.due(at) {
				count++
			}
		}
		if count < 10*c.least || count > 10*c.most+1 {
			t.Errorf("%d a second come as %.1f", c.rate, float64(count)/10)
		}
	}
}
