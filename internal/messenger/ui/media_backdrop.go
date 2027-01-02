// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"

	"komarugram/internal/messenger/model"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// Media narrower than their bubble are drawn in the middle of a tile as wide
// as the bubble, over their own picture stretched to cover the tile and
// blurred. The row is as high as with the picture alone: only how wide the
// tile is follows the bubble, so the heights kept of rows stay right.
//
// A picture that ends at both sides in one color, as a screenshot or a caption
// in a black frame does, goes on in it instead (sideColors).
//
// The blurred picture is made on the processor, for each frame of a GIF
// that plays too: it is backdropSide pixels across, each of a few samples of
// the frame, which costs less than the layers a blur of the GPU takes, and
// does not grow with the frame.

const (
	// backdropSide is the longer side of the blurred picture. It is drawn
	// many times larger, and the GPU smooths between its pixels.
	backdropSide = 40
	// backdropSamples is how many pixels of the source, each way, a pixel
	// of the blurred picture is the mean of.
	backdropSamples = 4
	// backdropRadius and backdropPasses are of the box blur over it: wide
	// enough for the steps between its pixels not to show.
	backdropRadius = 2
	backdropPasses = 3
	// albumProportion is how much wider than its picture, as a share, a tile
	// of an album may be for the picture to fill it.
	albumProportion = 0.15
	// sideSamples is how many places along a side of a picture tell its
	// color, each twice, sideDepth px from the edge and as far again: at the
	// edge itself a video often has a line of something else.
	sideSamples = 128
	sideDepth   = 1
	// sideNoise is how far from the color of its side, in a channel, a pixel
	// may be: what compressing it did. sideStrays is the share of the pixels
	// that may be of other colors, as a line across a screenshot is.
	sideNoise  = 10
	sideStrays = 0.03
)

// backdropGrid is how large the blurred picture under a tile of size is, in
// its own pixels: of the tile's proportions.
func backdropGrid(size image.Point) image.Point {
	long := max(size.X, size.Y, 1)
	return image.Pt(max(1, (size.X*backdropSide+long/2)/long), max(1, (size.Y*backdropSide+long/2)/long))
}

// backdropKey is a picture blurred for tiles of some proportions.
type backdropKey struct {
	im   image.Image
	grid image.Point
}

// Backdrop is im blurred to lie under a tile of size, made once while im is
// drawn and forgotten with its texture.
func (c *imageOps) Backdrop(im image.Image, size image.Point) image.Image {
	if c.backdrops == nil {
		c.backdrops = make(map[backdropKey]cachedImage)
	}
	key := backdropKey{im, backdropGrid(size)}
	out, ok := c.backdrops[key]
	if !ok {
		out.im = backdropPicture(im, key.grid)
	}
	out.seen = c.generation
	c.backdrops[key] = out
	return out.im
}

// backdropPicture is the middle of im, of the proportions of grid, made grid
// large and blurred.
func backdropPicture(im image.Image, grid image.Point) *image.RGBA {
	dst := image.NewRGBA(image.Rectangle{Max: grid})
	b := im.Bounds()
	if b.Empty() {
		return dst
	}
	// The part of im that covers the tile.
	w, h := b.Dx(), b.Dy()
	if w*grid.Y > h*grid.X {
		w = max(1, h*grid.X/grid.Y)
	} else {
		h = max(1, w*grid.Y/grid.X)
	}
	from := b.Min.Add(image.Pt((b.Dx()-w)/2, (b.Dy()-h)/2))
	// The columns sampled, in the middle of equal parts of it.
	const n = backdropSamples
	var columns [backdropSide * n]int
	xs := columns[:grid.X*n]
	for i := range xs {
		xs[i] = from.X + (2*i+1)*w/(2*len(xs))
	}
	var line [backdropSide * n]color.RGBA
	for y := range grid.Y {
		var sums [backdropSide][4]int
		for k := range n {
			sy := from.Y + (2*(y*n+k)+1)*h/(2*grid.Y*n)
			sampleLine(im, sy, xs, line[:len(xs)])
			for i, c := range line[:len(xs)] {
				s := &sums[i/n]
				s[0] += int(c.R)
				s[1] += int(c.G)
				s[2] += int(c.B)
				s[3] += int(c.A)
			}
		}
		for x := range grid.X {
			p := dst.Pix[y*dst.Stride+4*x:][:4]
			for c := range p {
				p[c] = uint8((sums[x][c] + n*n/2) / (n * n))
			}
		}
	}
	for range backdropPasses {
		for y := range grid.Y {
			blurLine(dst.Pix[y*dst.Stride:], 4, grid.X)
		}
		for x := range grid.X {
			blurLine(dst.Pix[4*x:], dst.Stride, grid.Y)
		}
	}
	return dst
}

// sampleLine puts in out the pixels of im at xs of line y.
func sampleLine(im image.Image, y int, xs []int, out []color.RGBA) {
	switch im := im.(type) {
	case *image.RGBA:
		row := im.Pix[im.PixOffset(im.Rect.Min.X, y):]
		for i, x := range xs {
			p := row[4*(x-im.Rect.Min.X):][:4]
			out[i] = color.RGBA{p[0], p[1], p[2], p[3]}
		}
	case *image.YCbCr:
		for i, x := range xs {
			c := im.YCbCrAt(x, y)
			r, g, b := color.YCbCrToRGB(c.Y, c.Cb, c.Cr)
			out[i] = color.RGBA{r, g, b, 255}
		}
	default:
		for i, x := range xs {
			r, g, b, a := im.At(x, y).RGBA()
			out[i] = color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
		}
	}
}

// blurLine is a box blur of n pixels of pix, step bytes from one to the next,
// those at the ends going on past them.
func blurLine(pix []uint8, step, n int) {
	const r, box = backdropRadius, 2*backdropRadius + 1
	var line [backdropSide + 2*r][4]int
	for i := range n + 2*r {
		p := pix[min(max(i-r, 0), n-1)*step:][:4]
		line[i] = [4]int{int(p[0]), int(p[1]), int(p[2]), int(p[3])}
	}
	var sum [4]int
	for i := range box - 1 {
		for c := range sum {
			sum[c] += line[i][c]
		}
	}
	for i := range n {
		p := pix[i*step:][:4]
		for c := range sum {
			sum[c] += line[i+box-1][c]
			p[c] = uint8((sum[c] + box/2) / box)
			sum[c] -= line[i][c]
		}
	}
}

// sidesKey is a picture of which rows lines are seen, or as many columns
// where the tile goes on over and under it (across).
type sidesKey struct {
	im     image.Image
	seen   int
	across bool
}

// pictureSides are the colors a picture ends in at its two sides, plain where
// each is of one.
type pictureSides struct {
	first, last color.NRGBA
	plain       bool
	seen        uint64
}

// Sides is sideColors of im drawn to cover at, told once while im is drawn:
// of its left and right, or, across, of its top and bottom.
func (c *imageOps) Sides(im image.Image, at image.Rectangle, across bool) pictureSides {
	// What at cuts off does not count.
	b := im.Bounds()
	seen := min(b.Dy(), max(1, b.Dx()*at.Dy()/max(1, at.Dx())))
	if across {
		seen = min(b.Dx(), max(1, b.Dy()*at.Dx()/max(1, at.Dy())))
	}
	key := sidesKey{im, seen, across}
	out, ok := c.sides[key]
	if !ok {
		out.first, out.last, out.plain = sideColors(im, seen, across)
	}
	out.seen = c.generation
	if c.sides == nil {
		c.sides = make(map[sidesKey]pictureSides)
	}
	c.sides[key] = out
	return out
}

// sideColors are the colors of the left and the right side of the middle seen
// lines of im, or, across, of the top and the bottom of as many columns; ok
// where each side is of one color.
func sideColors(im image.Image, seen int, across bool) (first, last color.NRGBA, ok bool) {
	b := im.Bounds()
	if b.Empty() {
		return first, last, false
	}
	long, deep := b.Dy(), b.Dx()
	if across {
		long, deep = deep, long
	}
	near := min(sideDepth, (deep-1)/2)
	far := min(2*sideDepth+1, (deep-1)/2)
	depths := [4]int{near, far, deep - 1 - far, deep - 1 - near}
	n := min(seen, sideSamples)
	along := func(i int) int { return (long-seen)/2 + (2*i+1)*seen/(2*n) }
	var sides [2][2 * sideSamples]color.RGBA
	if across {
		var xs [sideSamples]int
		for i := range n {
			xs[i] = b.Min.X + along(i)
		}
		for k, d := range depths {
			sampleLine(im, b.Min.Y+d, xs[:n], sides[k/2][k%2*n:][:n])
		}
	} else {
		var xs [4]int
		for k, d := range depths {
			xs[k] = b.Min.X + d
		}
		var line [4]color.RGBA
		for i := range n {
			sampleLine(im, b.Min.Y+along(i), xs[:], line[:])
			for k, c := range line {
				sides[k/2][k%2*n+i] = c
			}
		}
	}
	if first, ok = oneColor(sides[0][:2*n]); ok {
		last, ok = oneColor(sides[1][:2*n])
	}
	return first, last, ok
}

// oneColor is the color pixels are of, all but a few, give or take the noise.
func oneColor(pixels []color.RGBA) (color.NRGBA, bool) {
	// The middle value of each channel, which the few do not move.
	var counts [3][256]uint16
	for _, p := range pixels {
		counts[0][p.R]++
		counts[1][p.G]++
		counts[2][p.B]++
	}
	var middle [3]int
	for c := range counts {
		for sum := 0; ; middle[c]++ {
			if sum += int(counts[c][middle[c]]); 2*sum >= len(pixels) {
				break
			}
		}
	}
	off := func(v uint8, c int) bool { return max(int(v)-middle[c], middle[c]-int(v)) > sideNoise }
	var sum [3]int
	n := 0
	for _, p := range pixels {
		if p.A < 255 || off(p.R, 0) || off(p.G, 1) || off(p.B, 2) {
			continue
		}
		sum[0] += int(p.R)
		sum[1] += int(p.G)
		sum[2] += int(p.B)
		n++
	}
	if n == 0 || float64(len(pixels)-n) > sideStrays*float64(len(pixels)) {
		return color.NRGBA{}, false
	}
	return color.NRGBA{uint8((sum[0] + n/2) / n), uint8((sum[1] + n/2) / n), uint8((sum[2] + n/2) / n), 255}, true
}

// drawBackdrop draws what goes on from im in what it, drawn at at, leaves of a
// tile of size: the color of its sides, or itself blurred, always so where
// blur is set. It tells whether it was blurred.
func (c *imageOps) drawBackdrop(gtx layout.Context, im image.Image, size image.Point, at image.Rectangle, blur bool) (blurred bool) {
	tile := image.Rectangle{Max: size}
	at = at.Intersect(tile)
	if at == tile || tile.Empty() || at.Empty() || im.Bounds().Empty() {
		return false
	}
	across := at.Dx() == size.X
	var sides pictureSides
	if !blur {
		sides = c.Sides(im, at, across)
	}
	// It goes a pixel under the picture's edges: scaled, that may end within
	// its last pixel, and the plate under both showed there as a light line.
	if at = at.Inset(1); at.Min.X == 1 {
		at.Min.X = 0
	}
	if at.Max.X == size.X-1 {
		at.Max.X = size.X
	}
	if at.Min.Y == 1 {
		at.Min.Y = 0
	}
	if at.Max.Y == size.Y-1 {
		at.Max.Y = size.Y
	}
	if sides.plain {
		first, last := image.Rect(0, 0, at.Min.X, size.Y), image.Rect(at.Max.X, 0, size.X, size.Y)
		if across {
			first, last = image.Rect(0, 0, size.X, at.Min.Y), image.Rect(0, at.Max.Y, size.X, size.Y)
		}
		paint.FillShape(gtx.Ops, sides.first, clip.Rect(first).Op())
		paint.FillShape(gtx.Ops, sides.last, clip.Rect(last).Op())
		return false
	}
	small := c.Backdrop(im, size)
	picture := c.Op(small)
	grid := small.Bounds().Size()
	scale := f32.AffineId().Scale(f32.Point{}, f32.Pt(float32(size.X)/float32(grid.X), float32(size.Y)/float32(grid.Y)))
	// What lies under the picture would be drawn for nothing.
	for _, strip := range [...]image.Rectangle{
		image.Rect(0, 0, at.Min.X, size.Y),
		image.Rect(at.Max.X, 0, size.X, size.Y),
		image.Rect(at.Min.X, 0, at.Max.X, at.Min.Y),
		image.Rect(at.Min.X, at.Max.Y, at.Max.X, size.Y),
	} {
		if strip.Empty() {
			continue
		}
		area := clip.Rect(strip).Push(gtx.Ops)
		stretch := op.Affine(scale).Push(gtx.Ops)
		picture.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		stretch.Pop()
		area.Pop()
	}
	return true
}

// tilePicture is where in a tile of size, as wide as its bubble, the picture
// of media is drawn: in the middle, as large as it is of itself (natural), or
// wider where it was cropped and the tile has room for more of it. Where that
// leaves next to nothing at its sides it takes the whole tile, losing as
// little at its top and bottom: strips so thin look like a mistake. One that
// an album crops anyway (crop) may lose more.
func tilePicture(media *model.MessageMedia, natural, size image.Point, crop bool) image.Rectangle {
	if size.X <= natural.X {
		return image.Rectangle{Max: natural}
	}
	width := natural.X
	if media != nil && media.Width > 0 && media.Height > 0 {
		whole := int(int64(natural.Y) * int64(media.Width) / int64(media.Height))
		// A few pixels are of rounding.
		if whole > width+2 {
			width = min(whole, size.X)
		}
	}
	spare := tileProportion
	if crop {
		spare = albumProportion
	}
	if float64(size.X) <= float64(width)*(1+spare) {
		width = size.X
	}
	x := (size.X - width) / 2
	return image.Rect(x, 0, x+width, natural.Y)
}

// shapeWithin is the shape of what is drawn at r in a tile of shape: its
// corners are square where they are not the tile's own.
func shapeWithin(shape clip.RRect, r image.Rectangle) clip.RRect {
	size := shape.Rect.Size()
	shape.Rect = r
	if r.Min.X > 0 {
		shape.NW, shape.SW = 0, 0
	}
	if r.Max.X < size.X {
		shape.NE, shape.SE = 0, 0
	}
	return shape
}

// edgeMediaSize is how large the media of m that come to the edges of a
// bubble are of themselves within maxX, and how large the tile is that has
// the message's time: the last of an album's.
func (r *messageRow) edgeMediaSize(metric unit.Metric, m *model.Message, maxX int) (size, last image.Point) {
	if len(m.Attachments) > 1 {
		r.tiles, size = albumTiles(metric, maxX, r.pictureSizes(m), r.tiles[:0])
		return size, r.tiles[len(r.tiles)-1].Size()
	}
	size = mediaBox(metric, m.Kind, m.Media.Width, m.Media.Height, maxX)
	return size, size
}

// pictureSizes are the sizes of the pictures of the album m, kept in the row.
func (r *messageRow) pictureSizes(m *model.Message) []image.Point {
	r.albumSizes = r.albumSizes[:0]
	for i := range m.Attachments {
		var size image.Point
		if media := m.Attachments[i].Media; media != nil {
			size = image.Pt(media.Width, media.Height)
		}
		r.albumSizes = append(r.albumSizes, size)
	}
	return r.albumSizes
}

// widenTile is tile of an album from wide (albumTiles) in one to wide: as
// high, and as wide a share of its row.
func widenTile(tile image.Rectangle, from, to, gap int) image.Rectangle {
	if to <= from {
		return tile
	}
	share := func(w int) int { return int(int64(w) * int64(to-gap) / int64(max(1, from-gap))) }
	if tile.Min.X > 0 {
		tile.Min.X = share(tile.Min.X-gap) + gap
		tile.Max.X = to
	} else if tile.Max.X == from {
		tile.Max.X = to
	} else {
		tile.Max.X = share(tile.Dx())
	}
	return tile
}
