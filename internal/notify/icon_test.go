// SPDX-License-Identifier: Unlicense OR MIT

package notify

import (
	"bytes"
	"image/png"
	"testing"
)

// Android draws a shape in place of the picture: one with no hole in it, as
// of the logo's circle, would be a blot.
func TestStatusIcon(t *testing.T) {
	im, err := png.Decode(bytes.NewReader(statusIcon(48)))
	if err != nil {
		t.Fatal(err)
	}
	clear, solid := 0, 0
	for y := range 48 {
		for x := range 48 {
			switch _, _, _, a := im.At(x, y).RGBA(); {
			case a < 0x2000:
				clear++
			case a > 0xc000:
				solid++
			}
		}
	}
	if im.Bounds().Dx() != 48 || clear < 48*48/2 || solid < 48*48/10 {
		t.Errorf("%v: %d clear pixels, %d solid", im.Bounds(), clear, solid)
	}
}
