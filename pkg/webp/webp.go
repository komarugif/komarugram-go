// SPDX-License-Identifier: Unlicense OR MIT

// Package webp decodes WebP pictures in the colours they were made with,
// and registers itself with package image under "webp".
//
// It is used in place of golang.org/x/image/webp, whose decoders of the
// two bitstreams it is built on. That package returns a lossy picture as
// an image.YCbCr, which Go reads as JPEG has it, with luma in 0…255.
// WebP's luma is in 16…235, so black came out grey, white grey too, and
// every colour paler. The package registers itself when it is imported,
// and image.Decode takes the decoder registered first: nothing in the
// client may import it (TestNothingImportsTheOtherWebPDecoder).
package webp

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"io"

	"golang.org/x/image/riff"
	"golang.org/x/image/vp8"
	"golang.org/x/image/vp8l"
)

func init() {
	image.RegisterFormat("webp", "RIFF????WEBPVP8", Decode, DecodeConfig)
}

var errFormat = errors.New("webp: invalid format")

// maxSide is the longest side of a picture, by the format's 14 bits.
const maxSide = 1<<14 - 1

// Decode reads a picture. A lossy one is an *image.RGBA when it has no
// alpha and an *image.NRGBA when it has; a lossless one is an *image.NRGBA.
func Decode(r io.Reader) (image.Image, error) {
	im, _, err := decode(r, false)
	return im, err
}

// DecodeConfig returns the size of a picture and the color model Decode
// returns it in, without decoding it.
func DecodeConfig(r io.Reader) (image.Config, error) {
	_, config, err := decode(r, true)
	return config, err
}

func decode(r io.Reader, configOnly bool) (image.Image, image.Config, error) {
	fail := func(err error) (image.Image, image.Config, error) {
		if err == io.EOF {
			err = errFormat
		}
		return nil, image.Config{}, err
	}
	form, chunks, err := riff.NewReader(r)
	if err != nil {
		return fail(err)
	}
	if form != (riff.FourCC{'W', 'E', 'B', 'P'}) {
		return fail(errFormat)
	}
	var (
		canvas              image.Point
		extended, wantAlpha bool
		// withAlpha has the picture's alpha, and its colours once they
		// are decoded.
		withAlpha *image.NRGBA
	)
	for {
		id, size, data, err := chunks.Next()
		if err != nil {
			return fail(err)
		}
		switch string(id[:]) {
		case "VP8X":
			var head [10]byte
			if extended || size != uint32(len(head)) {
				return fail(errFormat)
			}
			if _, err := io.ReadFull(data, head[:]); err != nil {
				return fail(err)
			}
			extended = true
			wantAlpha = head[0]&(1<<4) != 0
			canvas.X = 1 + int(head[4]) + int(head[5])<<8 + int(head[6])<<16
			canvas.Y = 1 + int(head[7]) + int(head[8])<<8 + int(head[9])<<16
			if canvas.X > maxSide || canvas.Y > maxSide {
				return fail(errFormat)
			}
			if configOnly {
				model := color.RGBAModel
				if wantAlpha {
					model = color.NRGBAModel
				}
				return nil, image.Config{ColorModel: model, Width: canvas.X, Height: canvas.Y}, nil
			}

		case "ALPH":
			if !wantAlpha {
				return fail(errFormat)
			}
			wantAlpha = false
			if withAlpha, err = readAlpha(data, int64(size), canvas); err != nil {
				return fail(err)
			}

		case "VP8 ":
			if wantAlpha || int32(size) < 0 {
				return fail(errFormat)
			}
			d := vp8.NewDecoder()
			d.Init(data, int(size))
			head, err := d.DecodeFrameHeader()
			if err != nil {
				return fail(err)
			}
			if configOnly {
				return nil, image.Config{ColorModel: color.RGBAModel, Width: head.Width, Height: head.Height}, nil
			}
			if withAlpha != nil && canvas != image.Pt(head.Width, head.Height) {
				return fail(errFormat)
			}
			frame, err := d.DecodeFrame()
			if err != nil {
				return fail(err)
			}
			if withAlpha != nil {
				convert(withAlpha.Pix, withAlpha.Stride, frame)
				return withAlpha, image.Config{}, nil
			}
			im := image.NewRGBA(image.Rect(0, 0, head.Width, head.Height))
			for i := 3; i < len(im.Pix); i += 4 {
				im.Pix[i] = 255
			}
			convert(im.Pix, im.Stride, frame)
			return im, image.Config{}, nil

		case "VP8L":
			if withAlpha != nil {
				return fail(errFormat)
			}
			if configOnly {
				config, err := vp8l.DecodeConfig(data)
				return nil, config, err
			}
			im, err := vp8l.Decode(data)
			if err != nil {
				return fail(err)
			}
			return im, image.Config{}, nil
		}
	}
}

// readAlpha reads a chunk of alpha, of length bytes, into the alpha of a
// picture whose colours are still to come.
func readAlpha(r io.Reader, length int64, size image.Point) (*image.NRGBA, error) {
	var head [1]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	var im *image.NRGBA
	switch head[0] & 3 {
	case 0:
		// Checked before the picture's memory is taken: the size is only
		// what the file says.
		if length-1 < int64(size.X)*int64(size.Y) {
			return nil, errFormat
		}
		im = image.NewNRGBA(image.Rectangle{Max: size})
		row := make([]byte, size.X)
		for y := range size.Y {
			if _, err := io.ReadFull(r, row); err != nil {
				return nil, err
			}
			out := im.Pix[y*im.Stride:]
			for x, a := range row {
				out[x*4+3] = a
			}
		}
	case 1:
		// A lossless picture without its header, the alpha in its green.
		w, h := size.X-1, size.Y-1
		packed, err := vp8l.Decode(io.MultiReader(bytes.NewReader([]byte{
			0x2f, uint8(w), uint8(w>>8) | uint8(h<<6), uint8(h >> 2), uint8(h >> 10),
		}), r))
		if err != nil {
			return nil, err
		}
		// Its memory becomes the picture's.
		im = packed.(*image.NRGBA)
		for i := 0; i < len(im.Pix); i += 4 {
			im.Pix[i+3] = im.Pix[i+1]
		}
	default:
		return nil, errFormat
	}
	unfilter(im, head[0]>>2&3)
	return im, nil
}

// unfilter adds to each alpha the one it was predicted by: the one to the
// left (1), above (2), or left + above - above left (3). The first row is
// predicted from the left, and the first column from above, by all three.
func unfilter(im *image.NRGBA, filter byte) {
	if filter == 0 {
		return
	}
	for i := 7; i < im.Stride; i += 4 {
		im.Pix[i] += im.Pix[i-4]
	}
	for y := 1; y < im.Rect.Dy(); y++ {
		above, row := im.Pix[(y-1)*im.Stride:y*im.Stride], im.Pix[y*im.Stride:(y+1)*im.Stride]
		row[3] += above[3]
		for i := 7; i < len(row); i += 4 {
			switch filter {
			case 1:
				row[i] += row[i-4]
			case 2:
				row[i] += above[i]
			case 3:
				row[i] += uint8(min(max(int(row[i-4])+int(above[i])-int(above[i-4]), 0), 255))
			}
		}
	}
}
