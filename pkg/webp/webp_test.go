// SPDX-License-Identifier: Unlicense OR MIT

package webp

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"testing"
)

func read(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The PNGs of testdata are the pictures beside them as libwebp decodes them.
// Read with Go's conversion for JPEG, black comes out as 16 and white as 235.
func TestColoursAreLibwebps(t *testing.T) {
	for _, name := range []string{"lossy", "lossy-alpha", "lossless"} {
		data := read(t, name+".webp")
		im, format, err := image.Decode(bytes.NewReader(data))
		if err != nil || format != "webp" {
			t.Fatalf("%s: format %q, %v", name, format, err)
		}
		want, err := png.Decode(bytes.NewReader(read(t, name+".png")))
		if err != nil {
			t.Fatal(err)
		}
		config, err := DecodeConfig(bytes.NewReader(data))
		if size := want.Bounds().Size(); err != nil || image.Pt(config.Width, config.Height) != size || im.Bounds().Size() != size {
			t.Fatalf("%s is %v, by its config %dx%d (%v), want %v", name, im.Bounds(), config.Width, config.Height, err, size)
		}
		wrong := 0
		for y := range config.Height {
			for x := range config.Width {
				got := color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA)
				if want := color.NRGBAModel.Convert(want.At(x, y)).(color.NRGBA); got != want {
					if wrong++; wrong <= 3 {
						t.Errorf("%s: pixel %d,%d is %v, libwebp has %v", name, x, y, got, want)
					}
				}
			}
		}
		if wrong > 0 {
			t.Errorf("%s: %d pixels differ", name, wrong)
		}
	}
}

// chunk is a chunk of a RIFF file.
func chunk(id string, data []byte) []byte {
	out := binary.LittleEndian.AppendUint32([]byte(id), uint32(len(data)))
	out = append(out, data...)
	if len(data)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

func file(chunks ...[]byte) []byte {
	return chunk("RIFF", append([]byte("WEBP"), bytes.Join(chunks, nil)...))
}

// extended is the chunk of a picture w by h with alpha.
func extended(w, h int) []byte {
	return chunk("VP8X", []byte{1 << 4, 0, 0, 0, byte(w - 1), byte((w - 1) >> 8), 0, byte(h - 1), byte((h - 1) >> 8), 0})
}

// Alpha comes as it is or as what is left of it after a prediction.
func TestAlphaOfEveryFilter(t *testing.T) {
	lossy := read(t, "lossy.webp")
	opaque, err := Decode(bytes.NewReader(lossy))
	if err != nil {
		t.Fatal(err)
	}
	// The file is one chunk, after the header.
	frame := lossy[12:]
	w, h := opaque.Bounds().Dx(), opaque.Bounds().Dy()
	alpha := func(x, y int) int {
		if x < 0 || y < 0 {
			return 0
		}
		return (x*x*7 + y*31 + x*y) & 0xff
	}
	for filter := range 4 {
		data := []byte{byte(filter << 2)}
		for y := range h {
			for x := range w {
				left, above := alpha(x-1, y), alpha(x, y-1)
				predicted := 0
				switch {
				case filter == 0:
				case y == 0:
					predicted = left
				case x == 0 || filter == 2:
					predicted = above
				case filter == 1:
					predicted = left
				default:
					predicted = min(max(left+above-alpha(x-1, y-1), 0), 255)
				}
				data = append(data, byte(alpha(x, y)-predicted))
			}
		}
		im, err := Decode(bytes.NewReader(file(extended(w, h), chunk("ALPH", data), frame)))
		if err != nil {
			t.Fatalf("filter %d: %v", filter, err)
		}
		for y := range h {
			for x := range w {
				want := color.NRGBAModel.Convert(opaque.At(x, y)).(color.NRGBA)
				want.A = uint8(alpha(x, y))
				if got := im.At(x, y); got != want {
					t.Fatalf("filter %d: pixel %d,%d is %v, want %v", filter, x, y, got, want)
				}
			}
		}
	}
}

// Files come from strangers: a broken one is an error.
func TestBrokenFiles(t *testing.T) {
	frame := read(t, "lossy.webp")[12:]
	for name, data := range map[string][]byte{
		"alpha of another size":        file(extended(8, 8), chunk("ALPH", make([]byte, 65)), frame),
		"less alpha than pixels":       file(extended(16000, 16000), chunk("ALPH", make([]byte, 65)), frame),
		"alpha that is not there":      file(extended(49, 33), frame),
		"alpha of a picture of no one": file(chunk("ALPH", make([]byte, 65)), frame),
		"an empty alpha":               file(extended(49, 33), chunk("ALPH", nil), frame),
		"no picture":                   file(),
	} {
		if im, err := Decode(bytes.NewReader(data)); err == nil {
			t.Errorf("%s: decoded as %v", name, im.Bounds())
		}
	}
	for _, name := range []string{"lossy", "lossy-alpha", "lossless"} {
		data := read(t, name+".webp")
		for n := range len(data) {
			Decode(bytes.NewReader(data[:n]))
			broken := bytes.Clone(data)
			broken[n] ^= 0x55
			Decode(bytes.NewReader(broken))
		}
	}
}

// BenchmarkConvert converts a frame of the size of Telegram Desktop's
// sprites; "image/color" is what drawing it took before.
func BenchmarkConvert(b *testing.B) {
	frame := image.NewYCbCr(image.Rect(0, 0, 2304, 1152), image.YCbCrSubsampleRatio420)
	for i := range frame.Y {
		frame.Y[i] = uint8(i * 7)
	}
	for i := range frame.Cb {
		frame.Cb[i], frame.Cr[i] = uint8(i*3), uint8(i*5)
	}
	out := image.NewRGBA(frame.Rect)
	for name, run := range map[string]func(){
		"limited":     func() { convert(out.Pix, out.Stride, frame) },
		"image/color": func() { draw.Draw(out, out.Rect, frame, image.Point{}, draw.Src) },
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				run()
			}
		})
	}
}
