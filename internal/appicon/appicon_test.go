// SPDX-License-Identifier: Unlicense OR MIT

package appicon

import (
	"bytes"
	"testing"
	"time"
)

func TestImages(t *testing.T) {
	sizes := []int{16, 32, 256}
	for _, name := range []string{Default, NewYear} {
		for i, im := range ImagesOf(name, sizes...) {
			size := sizes[i]
			if b := im.Bounds(); b.Dx() != size || b.Dy() != size {
				t.Fatalf("%s, %dpx: bounds %v", name, size, b)
			}
			// The logo is a disc: its corners are transparent, its middle opaque.
			if a := im.NRGBAAt(0, 0).A; a != 0 {
				t.Errorf("%s, %dpx: corner alpha %d, want transparent", name, size, a)
			}
			if a := im.NRGBAAt(size/2, size/2).A; a != 255 {
				t.Errorf("%s, %dpx: middle alpha %d, want opaque", name, size, a)
			}
		}
	}
	// What packages are built with does not hang on the day.
	if !bytes.Equal(Image(32).Pix, ImagesOf(Default, 32)[0].Pix) {
		t.Error("Image is not the default icon")
	}
}

// The lines of the whole cat, and nothing between them: a filled shape would be
// a blot in a panel.
func TestSymbol(t *testing.T) {
	for _, size := range []int{24, 48, 96} {
		im := Symbol(size)
		alpha := func(x, y float64) uint8 { return im.RGBAAt(int(x*float64(size)), int(y*float64(size))).A }
		// In parts of the picture: the eyes, the mouth and the ends of the
		// whiskers; the forehead, the cheeks and the corners.
		for _, p := range [][2]float64{{.36, .525}, {.64, .525}, {.5, .85}, {.06, .577}, {.94, .577}} {
			if a := alpha(p[0], p[1]); a < 0xc0 {
				t.Errorf("%dpx: alpha %d at %v, want a line", size, a, p)
			}
		}
		for _, p := range [][2]float64{{.5, .4}, {.35, .7}, {.65, .7}, {.02, .02}, {.98, .02}, {.02, .98}, {.98, .98}} {
			if a := alpha(p[0], p[1]); a > 0x20 {
				t.Errorf("%dpx: alpha %d at %v, want nothing", size, a, p)
			}
		}
	}
}

func TestResolve(t *testing.T) {
	day := func(m time.Month, d, h int) time.Time { return time.Date(2026, m, d, h, 59, 59, 0, time.Local) }
	for _, c := range []struct {
		now  time.Time
		want string
	}{
		{day(time.November, 30, 23), Default},
		{day(time.December, 1, 0), NewYear},
		{day(time.December, 31, 23), NewYear},
		{day(time.January, 1, 23), NewYear},
		{day(time.January, 2, 0), Default},
		{day(time.June, 1, 0), Default},
	} {
		if got := Resolve(Auto, c.now); got != c.want {
			t.Errorf("on %v the icon is %s, want %s", c.now, got, c.want)
		}
		for _, name := range []string{Default, NewYear} {
			if got := Resolve(name, c.now); got != name {
				t.Errorf("on %v %s is chosen, and %s worn", c.now, name, got)
			}
		}
	}
}
