// SPDX-License-Identifier: Unlicense OR MIT

package notify

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"

	"komarugram/internal/appicon"
)

// statusIcon is the picture of Android's status bar as a PNG, size pixels
// square: the lines of the logo alone, white, since Android draws the shape
// in a color of its own, with an edge as Android's own icons have.
func statusIcon(size int) []byte {
	edge := size / 24
	lines := appicon.Symbol(size - 2*edge)
	im := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(im, lines.Rect.Add(image.Pt(edge, edge)), lines, image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		// Of a picture in memory: only its size could be wrong.
		panic(err)
	}
	return b.Bytes()
}
