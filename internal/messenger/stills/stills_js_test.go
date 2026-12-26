// SPDX-License-Identifier: Unlicense OR MIT

package stills

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"syscall/js"
	"testing"
)

func needPage(t testing.TB) {
	if !js.Global().Get("Worker").Truthy() || !js.Global().Get("document").Truthy() {
		t.Skip("no page with workers")
	}
}

// The worker's picture is the one Go makes, as near as two decoders and two
// filters come. It needs a page: docs/BUILD_WEB.md.
func TestWorkerDecodes(t *testing.T) {
	needPage(t)
	clear := image.NewNRGBA(image.Rect(0, 0, 200, 120))
	for y := range 120 {
		for x := range 200 {
			clear.SetNRGBA(x, y, color.NRGBA{uint8(x), 220, uint8(y), uint8(x * 255 / 199)})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, clear); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		data []byte
		want image.Point
	}{
		{"photo", photoJPEG(t, 1600, 1200), image.Pt(1600, 1200)},
		{"photo scaled", photoJPEG(t, 1600, 1200), image.Pt(400, 300)},
		{"clear", b.Bytes(), image.Pt(200, 120)},
		{"clear scaled", b.Bytes(), image.Pt(100, 60)},
	} {
		got, err := shared.decode(context.Background(), c.data, c.want)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		here, err := decodeHere(c.data, c.want)
		if err != nil {
			t.Fatal(err)
		}
		var sum, most int
		for i, v := range got.Pix {
			d := int(v) - int(here.Pix[i])
			d = max(d, -d)
			sum, most = sum+d, max(most, d)
		}
		mean := float64(sum) / float64(len(got.Pix))
		t.Logf("%s: off by %.2f, %d at most", c.name, mean, most)
		if mean > 1.5 {
			t.Errorf("%s is off by %.2f", c.name, mean)
		}
	}
}

// What the worker cannot decode says so, and a request given up is
// forgotten.
func TestWorkerFails(t *testing.T) {
	needPage(t)
	if _, err := shared.decode(context.Background(), []byte("not a picture"), image.Pt(9, 9)); err == nil {
		t.Error("what is no picture is decoded")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Decode(ctx, photoJPEG(t, 1600, 1200), nil); err != nil && !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if len(shared.waiting) != 0 {
		t.Errorf("%d requests are kept", len(shared.waiting))
	}
}
