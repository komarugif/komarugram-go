// SPDX-License-Identifier: Unlicense OR MIT

package roundvideo

import "image"

// planes are a camera's picture in memory, 4:2:0, as it lies there.
type planes struct {
	width, height int
	y, cb, cr     []byte
	// yStride and cStride are how far the rows of luma and of chroma are from
	// each other, and cStep how far the samples of chroma are in theirs: 2
	// where the two lie in turn.
	yStride, cStride, cStep int
}

// valid reports whether the planes hold a picture of that size.
func (p planes) valid() bool {
	cw, ch := p.width/2, p.height/2
	if cw <= 0 || ch <= 0 || p.cStep < 1 || p.yStride < p.width || p.cStride < p.cStep*(cw-1)+1 {
		return false
	}
	// The last row need not be there to its stride.
	chroma := p.cStride*(ch-1) + p.cStep*(cw-1) + 1
	return len(p.y) >= p.yStride*(p.height-1)+p.width && len(p.cb) >= chroma && len(p.cr) >= chroma
}

// upright scales the square in the middle of p into dst, a square of an even
// side, turned clockwise by turn degrees, a multiple of 90, and then seen in
// a mirror if mirror is set.
func (p planes) upright(dst *image.YCbCr, turn int, mirror bool) {
	// The square starts at even places, where the chroma has its samples.
	side := min(p.width, p.height) &^ 1
	left, top := (p.width-side)/2&^1, (p.height-side)/2&^1
	d := dst.Rect.Dx()
	place(dst.Y, dst.YStride, d, p.y[top*p.yStride+left:], p.yStride, 1, side, turn, mirror)
	at := top/2*p.cStride + left/2*p.cStep
	place(dst.Cb, dst.CStride, d/2, p.cb[at:], p.cStride, p.cStep, side/2, turn, mirror)
	place(dst.Cr, dst.CStride, d/2, p.cr[at:], p.cStride, p.cStep, side/2, turn, mirror)
}

// place is upright for one plane, from a square of n samples to one of d, each
// made of the four about its place.
func place(dst []byte, dstStride, d int, src []byte, stride, step, n, turn int, mirror bool) {
	// Places are in 1/65536 of a sample.
	const one = 1 << 16
	scale := n * one / d
	along := make([]int, d) // the place in the source of each place in dst
	for i := range along {
		along[i] = min(max(i*scale+scale/2-one/2, 0), (n-1)*one)
	}
	last := (n - 1) * one
	for v := range d {
		row := dst[v*dstStride:][:d]
		for u := range row {
			x, y := along[u], along[v]
			if mirror {
				x = last - x
			}
			switch turn {
			case 90:
				x, y = y, last-x
			case 180:
				x, y = last-x, last-y
			case 270:
				x, y = last-y, x
			}
			fx, fy := x&(one-1)>>8, y&(one-1)>>8
			at := y>>16*stride + x>>16*step
			// Beyond the last sample lies the last again.
			right, below := step, stride
			if x>>16 == n-1 {
				right = 0
			}
			if y>>16 == n-1 {
				below = 0
			}
			a := int(src[at])*(256-fx) + int(src[at+right])*fx
			b := int(src[at+below])*(256-fx) + int(src[at+below+right])*fx
			row[u] = byte((a*(256-fy) + b*fy + 1<<15) >> 16)
		}
	}
}

// Cameras give the full range of levels, and video has the limited one.
var limitedLuma, limitedChroma = func() (y, c [256]byte) {
	for i := range y {
		y[i] = byte(16 + (i*219+127)/255)
		c[i] = byte((i*224 + 16*255 + 127) / 255)
	}
	return
}()

// limit makes src's levels of the limited range, in dst of the same size.
func limit(dst, src *image.YCbCr) {
	for i, v := range src.Y {
		dst.Y[i] = limitedLuma[v]
	}
	for i, v := range src.Cb {
		dst.Cb[i] = limitedChroma[v]
	}
	for i, v := range src.Cr {
		dst.Cr[i] = limitedChroma[v]
	}
}

// uprightTurn is by how many degrees, clockwise, the pictures of a camera are
// turned to be upright: orientation is the sensor's in the device, screen how
// far the screen's picture is turned from the device's own.
func uprightTurn(orientation, screen int, front bool) int {
	if !front {
		// On the back the sensor sees the device turn the other way.
		screen = -screen
	}
	return ((orientation+screen)%360 + 360) % 360
}
