// SPDX-License-Identifier: Unlicense OR MIT

package notify

import (
	"bytes"
	"image"
	"image/color"
	"image/png"

	"komarugram/internal/appicon"
	"komarugram/pkg/resample"
)

// statusIcon is the picture of Android's status bar as a PNG, size pixels
// square: the lines of the logo alone, white, since Android draws the shape
// in a color of its own. They are told from the dark circle under them by
// their red.
func statusIcon(size int) []byte {
	logo := appicon.Image(4 * size)
	lines := image.NewNRGBA(logo.Rect)
	var box image.Rectangle
	for y := range logo.Rect.Dy() {
		for x := range logo.Rect.Dx() {
			c := logo.NRGBAAt(x, y)
			alpha := uint8(min(max(int(c.R)-70, 0)*255/170, 255) * int(c.A) / 255)
			lines.SetNRGBA(x, y, color.NRGBA{255, 255, 255, alpha})
			if alpha > 40 {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	// A square around them, with an edge as Android's own icons have.
	side := max(box.Dx(), box.Dy()) * 13 / 12
	at := box.Min.Add(box.Size().Div(2)).Sub(image.Pt(side/2, side/2))
	square := image.NewNRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			square.SetNRGBA(x, y, lines.NRGBAAt(at.X+x, at.Y+y))
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, resample.Resize(square, size, size)); err != nil {
		// Of a picture in memory: only its size could be wrong.
		panic(err)
	}
	return b.Bytes()
}
