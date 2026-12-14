// SPDX-License-Identifier: Unlicense OR MIT

package sandbox_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"komarugram/assets"
	"komarugram/pkg/lottie"
	"komarugram/pkg/sandbox"
	"komarugram/pkg/vp9"
)

// An unbounded loop must not block the page. After killing its worker,
// create enough instances to use both pool slots again.
func TestWorkerTimeoutAndRecovery(t *testing.T) {
	ctx := context.Background()
	rt, err := sandbox.NewRuntime(ctx, sandbox.Limits{Memory: 1 << 20, Slow: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close(ctx)
	// (module (func (export "f") (loop br 0)))
	loop := []byte{
		0, 97, 115, 109, 1, 0, 0, 0,
		1, 4, 1, 96, 0, 0,
		3, 2, 1, 0,
		7, 5, 1, 1, 'f', 0, 0,
		10, 9, 1, 7, 0, 3, 64, 12, 0, 11, 11,
	}
	run := func(code []byte) error {
		compiled, err := rt.CompileModule(ctx, code)
		if err != nil {
			t.Fatal(err)
		}
		m, err := rt.Open(ctx, compiled)
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close(ctx)
		_, err = m.ExportedFunction("f").Call(ctx)
		return err
	}
	if err := run(loop); !errors.Is(err, sandbox.ErrSlow) {
		t.Fatalf("loop returned %v", err)
	}
	// Replace the branch and its operand with two nops.
	loop[len(loop)-4], loop[len(loop)-3] = 1, 1
	for range 2 {
		if err := run(loop); err != nil {
			t.Fatal(err)
		}
	}
}

// The browser test page starts with no checkout in its filesystem.
func TestWorkerFrames(t *testing.T) {
	ctx := context.Background()
	data, err := assets.DemoStickers.ReadFile("stickers/sample.tgs")
	if err != nil {
		t.Fatal(err)
	}
	rt, err := lottie.NewRuntime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close(ctx)
	a, err := rt.Open(ctx, "sample", data, 128)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	first, _, err := a.FrameAt(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	pixels := bytes.Clone(first.Pix)
	second, _, err := a.FrameAt(ctx, time.Second/6)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(pixels, second.Pix) {
		t.Fatal("animation did not advance")
	}
	for i := 0; i < len(pixels); i += 4 {
		if max(pixels[i], pixels[i+1], pixels[i+2]) > pixels[i+3] {
			t.Fatal("straight alpha returned to Gio")
		}
	}
	webm, err := assets.DemoStickers.ReadFile("stickers/circle.webm")
	if err != nil {
		t.Fatal(err)
	}
	video, err := vp9.NewRuntime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer video.Close(ctx)
	sticker, err := video.OpenSticker(ctx, "circle", webm)
	if err != nil {
		t.Fatal(err)
	}
	defer sticker.Close(ctx)
	frame, err := sticker.FrameAt(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if frame.Rect.Dx() != 512 || frame.Rect.Dy() != 512 {
		t.Fatalf("frame bounds %v", frame.Rect)
	}
}
