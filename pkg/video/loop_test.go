// SPDX-License-Identifier: Unlicense OR MIT

package video

import (
	"image"
	"image/color"
	"image/gif"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"komarugram/internal/testenv"
)

// TestPlayerLoopsInOneProcess checks that a looping clip keeps its ffmpeg
// instead of starting one for every pass.
func TestPlayerLoopsInOneProcess(t *testing.T) {
	testenv.Integration(t, "runs FFmpeg")
	if runtime.GOOS != "linux" {
		t.Skip("counts processes in /proc")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip(err)
	}
	// Five frames of 60 ms: a pass takes 0.3 s.
	g := &gif.GIF{}
	palette := color.Palette{color.Black, color.White}
	for n := range 5 {
		im := image.NewPaletted(image.Rect(0, 0, 32, 32), palette)
		im.SetColorIndex(n*6, 16, 1)
		g.Image = append(g.Image, im)
		g.Delay = append(g.Delay, 6)
	}
	path := filepath.Join(t.TempDir(), "loop.gif")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := gif.EncodeAll(f, g); err != nil {
		t.Fatal(err)
	}
	f.Close()
	p, err := NewPlayer(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	p.Start()
	defer p.Stop()
	var decoder []string
	frames := map[*image.RGBA]bool{}
	deadline := time.Now().Add(5 * time.Second)
	for len(frames) < 10 {
		im, err := p.Frame()
		if err != nil {
			t.Fatal(err)
		}
		if im != nil {
			if len(frames) == 0 {
				decoder = testenv.ChildPIDs(t, "ffmpeg")
				if len(decoder) != 1 {
					t.Fatalf("expected one playing decoder, got %v", decoder)
				}
			}
			frames[im] = true
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d distinct frames from a five-frame clip", len(frames))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := testenv.ChildPIDs(t, "ffmpeg"); !slices.Equal(decoder, got) {
		t.Fatalf("loop changed the playing decoder: %v -> %v", decoder, got)
	}
}
