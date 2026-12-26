// SPDX-License-Identifier: Unlicense OR MIT

package vp9

import (
	"context"
	"image"
	"syscall/js"
	"testing"
	"time"

	"komarugram/assets"
)

// The browser's frames are those of the decoders here, as near as two
// conversions come, over more than a loop and at sizes that take each path of
// the scaler. It needs a page: docs/BUILD_WEB.md.
func TestPageFrames(t *testing.T) {
	if !js.Global().Get("VideoDecoder").Truthy() || !js.Global().Get("document").Truthy() {
		t.Skip("no page with a VP9 decoder")
	}
	data, err := assets.DemoStickers.ReadFile("stickers/circle.webm")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	rt, err := NewRuntime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close(ctx)
	open := func() *Sticker {
		s, err := rt.OpenSticker(ctx, "circle", data)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	paged, here := open(), open()
	defer paged.Close(ctx)
	defer here.Close(ctx)
	if err := here.leavePage(ctx); err != nil {
		t.Fatal(err)
	}
	for _, side := range []int{240, 256, 512, 72} {
		size := image.Pt(side, side)
		var took [2]time.Duration
		most, mean := 0, 0.0
		// Frames are skipped, as they are when the page is late.
		for i := 0; i < 2*paged.FrameCount(); i += 1 + i%3 {
			at := time.Duration(i) * paged.File.FrameDuration
			var frames [2]*image.RGBA
			for k, s := range []*Sticker{paged, here} {
				started := time.Now()
				if frames[k], err = s.FrameSized(ctx, at, size); err != nil {
					t.Fatal(err)
				}
				took[k] += time.Since(started)
			}
			if !paged.InPage() {
				t.Fatalf("the browser did not decode frame %d", i)
			}
			worst, sum := 0, 0
			for p, v := range frames[0].Pix {
				d := max(int(v)-int(frames[1].Pix[p]), int(frames[1].Pix[p])-int(v))
				worst, sum = max(worst, d), sum+d
			}
			most, mean = max(most, worst), max(mean, float64(sum)/float64(len(frames[0].Pix)))
		}
		t.Logf("size %d: %v in the page, %v here; off by up to %d, %.3f on average", side, took[0], took[1], most, mean)
		// Firefox converts its frames to RGB itself, with the chroma placed
		// otherwise at the edges.
		if most > 10 || mean > .2 {
			t.Errorf("size %d: the browser's frames are others", side)
		}
	}
}

// A sticker the browser fails on goes on in the decoders here, from the
// frame it was at.
func TestPageFails(t *testing.T) {
	if !js.Global().Get("VideoDecoder").Truthy() || !js.Global().Get("document").Truthy() {
		t.Skip("no page with a VP9 decoder")
	}
	data, err := assets.DemoStickers.ReadFile("stickers/circle.webm")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	rt, err := NewRuntime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close(ctx)
	s, err := rt.OpenSticker(ctx, "circle", data)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	// The worker does not know it any more.
	w := &stickerWorker
	w.mu.Lock()
	w.worker.Call("postMessage", map[string]any{"op": "close", "id": s.page.id})
	w.mu.Unlock()
	if _, err := s.FrameSized(ctx, 3*s.File.FrameDuration, image.Pt(100, 100)); err != nil {
		t.Fatal(err)
	}
	if s.InPage() || s.index != 3 {
		t.Fatalf("in the page: %v, at frame %d", s.InPage(), s.index)
	}
}
