// SPDX-License-Identifier: Unlicense OR MIT

package stills

import (
	"bytes"
	"context"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// photo is a picture w×h of slopes and an edge.
func photo(w, h int) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), 90, 255}
			if x > w/2 {
				c.B = 200
			}
			im.SetRGBA(x, y, c)
		}
	}
	return im
}

func photoJPEG(t testing.TB, w, h int) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, photo(w, h), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func half(w, h int) image.Point { return image.Pt(w/2, h/2) }

func TestDecodeScales(t *testing.T) {
	data := photoJPEG(t, 300, 200)
	for _, c := range []struct {
		size Size
		want image.Point
	}{{nil, image.Pt(300, 200)}, {half, image.Pt(150, 100)}} {
		im, err := Decode(context.Background(), data, c.size)
		if err != nil {
			t.Fatal(err)
		}
		if im.Rect != (image.Rectangle{Max: c.want}) {
			t.Errorf("the picture is %v, not %v", im.Rect, c.want)
		}
	}
}

// A picture of too many pixels is refused by its header, not decoded.
func TestDecodeRefuses(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	// The width and the height are at 16 and 20, the sum of the header at 29.
	copy(data[16:], []byte{0, 0, 0x20, 1})
	sum := crc32.ChecksumIEEE(data[12:29])
	copy(data[29:], []byte{byte(sum >> 24), byte(sum >> 16), byte(sum >> 8), byte(sum)})
	if _, err := Decode(context.Background(), data, nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a wide picture: %v", err)
	}
	if _, err := Decode(context.Background(), []byte("not a picture"), nil); err == nil {
		t.Error("what is no picture is decoded")
	}
}
