// SPDX-License-Identifier: Unlicense OR MIT

package camera

import "image"

// Planes are a camera's picture in memory, 4:2:0, as it lies there.
type Planes struct {
	width, height int
	y, cb, cr     []byte
	// yStride and cStride are how far the rows of luma and of chroma are from
	// each other, and cStep how far the samples of chroma are in theirs: 2
	// where the two lie in turn.
	yStride, cStride, cStep int
}

// valid reports whether the planes hold a picture of that size.
func (p Planes) valid() bool {
	cw, ch := p.width/2, p.height/2
	if cw <= 0 || ch <= 0 || p.cStep < 1 || p.yStride < p.width || p.cStride < p.cStep*(cw-1)+1 {
		return false
	}
	// The last row need not be there to its stride.
	chroma := p.cStride*(ch-1) + p.cStep*(cw-1) + 1
	return len(p.y) >= p.yStride*(p.height-1)+p.width && len(p.cb) >= chroma && len(p.cr) >= chroma
}

// Upright scales the middle of p into dst, of even sides: as much of it as has
// dst's shape once turned clockwise by turn degrees, a multiple of 90, and then
// seen in a mirror if mirror is set.
func (p Planes) Upright(dst *image.YCbCr, turn int, mirror bool) {
	d := dst.Rect.Size()
	want := d
	if turn%180 != 0 {
		want.X, want.Y = want.Y, want.X
	}
	from := image.Pt(p.width, p.width*want.Y/want.X)
	if from.Y > p.height {
		from = image.Pt(p.height*want.X/want.Y, p.height)
	}
	// It starts at even places, where the chroma has its samples.
	from.X, from.Y = max(from.X&^1, 2), max(from.Y&^1, 2)
	left, top := (p.width-from.X)/2&^1, (p.height-from.Y)/2&^1
	place(dst.Y, dst.YStride, d, p.y[top*p.yStride+left:], p.yStride, 1, from, turn, mirror)
	at := top/2*p.cStride + left/2*p.cStep
	d, from = d.Div(2), from.Div(2)
	place(dst.Cb, dst.CStride, d, p.cb[at:], p.cStride, p.cStep, from, turn, mirror)
	place(dst.Cr, dst.CStride, d, p.cr[at:], p.cStride, p.cStep, from, turn, mirror)
}

// place is Upright for one plane, from a part of the size from to one of the
// size d, each sample made of the four about its place.
func place(dst []byte, dstStride int, d image.Point, src []byte, stride, step int, from image.Point, turn int, mirror bool) {
	// Places are in 1/65536 of a sample, and those along each side of dst are
	// found first, in the part as it is once upright.
	const one = 1 << 16
	upright := from
	if turn%180 != 0 {
		upright.X, upright.Y = upright.Y, upright.X
	}
	along := func(d, n int) []int {
		at, scale := make([]int, d), n*one/d
		for i := range at {
			at[i] = min(max(i*scale+scale/2-one/2, 0), (n-1)*one)
		}
		return at
	}
	alongX, alongY := along(d.X, upright.X), along(d.Y, upright.Y)
	lastX, lastY := (upright.X-1)*one, (upright.Y-1)*one
	if mirror {
		for i, x := range alongX {
			alongX[i] = lastX - x
		}
	}
	for v, atY := range alongY {
		row := dst[v*dstStride:][:d.X]
		for u := range row {
			x, y := alongX[u], atY
			switch turn {
			case 90:
				x, y = y, lastX-x
			case 180:
				x, y = lastX-x, lastY-y
			case 270:
				x, y = lastY-y, x
			}
			fx, fy := x&(one-1)>>8, y&(one-1)>>8
			at := y>>16*stride + x>>16*step
			// Beyond the last sample lies the last again.
			right, below := step, stride
			if x>>16 == from.X-1 {
				right = 0
			}
			if y>>16 == from.Y-1 {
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

// Limit makes src's levels of the limited range, in dst of the same size.
func Limit(dst, src *image.YCbCr) {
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
