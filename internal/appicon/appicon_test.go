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

// The lines alone: a filled shape would be a blot in a panel.
func TestSymbol(t *testing.T) {
	const size = 48
	im := Symbol(size)
	clear, solid := 0, 0
	for i := 3; i < len(im.Pix); i += 4 {
		switch a := im.Pix[i]; {
		case a < 0x20:
			clear++
		case a > 0xc0:
			solid++
		}
	}
	if clear < size*size/2 || solid < size*size/10 {
		t.Errorf("%d clear pixels, %d solid", clear, solid)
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
