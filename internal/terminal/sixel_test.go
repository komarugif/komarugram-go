// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

// readSixels is the picture a terminal makes of data, as VT330/VT340's manual
// has it, and how many colors it was told of.
func readSixels(t *testing.T, data string) (im *image.RGBA, colors int) {
	t.Helper()
	m := regexp.MustCompile(`^\x1bP0;1;0q"1;1;(\d+);(\d+)([!-~]*)\x1b\\$`).FindStringSubmatch(data)
	if m == nil {
		t.Fatalf("no sixels: %.60q", data)
	}
	w, _ := strconv.Atoi(m[1])
	h, _ := strconv.Atoi(m[2])
	im = image.NewRGBA(image.Rect(0, 0, w, h))
	palette := map[int]color.RGBA{}
	x, y, current, repeat := 0, 0, 0, 1
	for rest := m[3]; rest != ""; {
		c := rest[0]
		rest = rest[1:]
		numbers := func() (out []int) {
			n := strings.IndexFunc(rest, func(r rune) bool { return r != ';' && (r < '0' || r > '9') })
			if n < 0 {
				n = len(rest)
			}
			for _, s := range strings.Split(rest[:n], ";") {
				v, err := strconv.Atoi(s)
				if err != nil {
					t.Fatalf("not a number: %q", rest[:n])
				}
				out = append(out, v)
			}
			rest = rest[n:]
			return out
		}
		switch {
		case c == '#':
			n := numbers()
			current = n[0]
			if len(n) == 5 {
				of := func(v int) uint8 { return uint8((v*255 + 50) / 100) }
				palette[current] = color.RGBA{of(n[2]), of(n[3]), of(n[4]), 255}
			}
		case c == '!':
			repeat = numbers()[0]
		case c == '$':
			x = 0
		case c == '-':
			x, y = 0, y+6
		case c >= '?' && c <= '~':
			for range repeat {
				for i := range 6 {
					if (c-'?')>>i&1 != 0 {
						if x >= w || y+i >= h {
							t.Fatalf("a pixel at %d,%d of %d×%d", x, y+i, w, h)
						}
						im.SetRGBA(x, y+i, palette[current])
					}
				}
				x++
			}
			repeat = 1
		default:
			t.Fatalf("%q among sixels", c)
		}
	}
	return im, len(palette)
}

// sunset is a picture of even changes, with a frame that is transparent.
func sunset(w, h int) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 2; y < h-2; y++ {
		for x := 2; x < w-2; x++ {
			im.SetRGBA(x, y, color.RGBA{uint8(255 * x / w), uint8(255 * y / h), uint8(128 + 100*math.Sin(float64(x+y)/20)), 255})
		}
	}
	return im
}

// What a terminal reads of a picture is the picture, near enough for as many
// colors as it has, whatever its size is, and any part of it.
func TestSixels(t *testing.T) {
	for _, c := range []struct {
		w, h, colors int
		most         float64
	}{{120, 85, 256, 9}, {121, 84, 1024, 9}, {120, 90, 16, 60}, {7, 5, 256, 9}} {
		im := sunset(c.w, c.h)
		s := newSixels(im, c.colors)
		for _, part := range []image.Rectangle{im.Rect, image.Rect(c.w/3, c.h/2, c.w, c.h)} {
			var b bytes.Buffer
			s.write(&b, part)
			got, colors := readSixels(t, b.String())
			if colors > min(c.colors, mostColors) || got.Rect.Size() != part.Size() {
				t.Fatalf("%v of %d colors for %v of %d", got.Rect, colors, part, c.colors)
			}
			// Means of blocks: the errors of the pixels are spread.
			const block = 5
			for y := 5; y+block < part.Dy()-3; y += block {
				for x := 5; x+block < part.Dx()-3; x += block {
					var sum [3]float64
					for dy := range block {
						for dx := range block {
							a, b := im.RGBAAt(part.Min.X+x+dx, part.Min.Y+y+dy), got.RGBAAt(x+dx, y+dy)
							for i, d := range [3]int{int(a.R) - int(b.R), int(a.G) - int(b.G), int(a.B) - int(b.B)} {
								sum[i] += float64(d) / (block * block)
							}
						}
					}
					for _, d := range sum {
						if math.Abs(d) > c.most {
							t.Fatalf("%d×%d in %d colors is off by %v at %d,%d", c.w, c.h, c.colors, sum, x, y)
						}
					}
				}
			}
			for x := range part.Dx() {
				if want := im.RGBAAt(part.Min.X+x, part.Max.Y-1).A; got.RGBAAt(x, part.Dy()-1).A != want {
					t.Fatal("a transparent pixel is painted")
				}
			}
		}
	}
	// Pictures of one color, and of none.
	var b bytes.Buffer
	newSixels(image.NewRGBA(image.Rect(0, 0, 8, 8)), 16).write(&b, image.Rect(0, 0, 8, 8))
	if _, colors := readSixels(t, b.String()); colors != 0 {
		t.Errorf("%d colors of nothing", colors)
	}
	one := image.NewRGBA(image.Rect(0, 0, 300, 6))
	for i := range one.Pix {
		one.Pix[i] = 255
	}
	b.Reset()
	newSixels(one, 16).write(&b, one.Rect)
	if want := "\x1bP0;1;0q\"1;1;300;6#0;2;100;100;100#0!300~\x1b\\"; b.String() != want {
		t.Errorf("%q, want %q", b.String(), want)
	}
}

// Sixels are asked about in two turns, and taken only without kitty's
// protocol.
func TestSixelsAreAskedFor(t *testing.T) {
	s, out, told := graphicsScreen(t)
	s.graphics.hear([]byte("\x1b[?62;1;2c"))
	if s.Sixel() || out.Len() != 0 {
		t.Errorf("a terminal without sixels is asked %q", out)
	}
	s.graphics.hear([]byte("\x1b[?63;1;2;"))
	s.graphics.hear([]byte("4;6c"))
	if s.Sixel() || out.String() != askSixels {
		t.Errorf("asked %q", out)
	}
	s.graphics.hear([]byte("\x1b[6;20;10t\x1b[?1;0;16S\x1b[?2;0;800;480S\x1b[?63;1;2;4;6c"))
	if !s.Sixel() || s.Graphics() || *told != 1 || s.graphics.colors.Load() != 16 {
		t.Errorf("sixels %v, told %d times, %d colors", s.Sixel(), *told, s.graphics.colors.Load())
	}
	if s.MostPixels() != image.Pt(800, 480) || s.CellPixels() != image.Pt(10, 20) {
		t.Errorf("at most %v, a cell of %v", s.MostPixels(), s.CellPixels())
	}

	s, out, _ = graphicsScreen(t)
	s.graphics.hear([]byte("\x1b_Gi=31;OK\x1b\\\x1b[?62;4c"))
	if s.Sixel() || !s.Graphics() || out.Len() != 0 {
		t.Error("sixels are taken before kitty's protocol")
	}
	// The number of the model is no attribute.
	if hasSixels([]byte("4")) || hasSixels([]byte("4;6")) || !hasSixels([]byte("62;1;4")) {
		t.Error("the attributes are misread")
	}
}

// syncedScreen counts how often all is drawn anew.
type syncedScreen struct {
	tcell.SimulationScreen
	synced int
}

func (s *syncedScreen) Sync() { s.synced++; s.SimulationScreen.Sync() }

// A picture is painted once where it stands, and again where it moves to; all is
// drawn anew only when it was lost.
func TestSixelsOnTheScreen(t *testing.T) {
	s, out, _ := graphicsScreen(t)
	inner := &syncedScreen{SimulationScreen: s.Screen.(tcell.SimulationScreen)}
	s.Screen = inner
	s.graphics.hear([]byte("\x1b[?62;4c\x1b[?62;4c"))
	out.Reset()
	g, err := s.Upload(sunset(80, 60), image.Pt(8, 4))
	if err != nil || out.Len() != 0 {
		t.Fatalf("%v, %d bytes sent before it shows", err, out.Len())
	}
	step := func(what string, sent []string, synced int) {
		t.Helper()
		var at []string
		for _, m := range regexp.MustCompile(`\x1b\[(\d+;\d+)H(\x1bP[^\x1b]*\x1b\\)`).FindAllStringSubmatch(out.String(), -1) {
			im, _ := readSixels(t, m[2])
			at = append(at, m[1]+" "+im.Rect.Max.String())
		}
		if strings.Join(at, " ") != strings.Join(sent, " ") || inner.synced != synced {
			t.Errorf("%s: painted %q, drawn anew %d times, want %q and %d", what, at, inner.synced, sent, synced)
		}
		out.Reset()
		inner.synced = 0
	}
	draw(s, g, 3, 0, "")
	step("shown", []string{"1;4 (80,60)"}, 1)
	draw(s, g, 3, 0, "")
	step("the same frame", nil, 0)
	draw(s, g, 4, 0, "")
	step("moved", []string{"1;5 (80,60)"}, 0)
	draw(s, g, 4, 3, "")
	step("not on the last row", []string{"4;5 (80,30)"}, 0)
	s.Sync()
	step("all anew", []string{"4;5 (80,30)"}, 1)
	draw(s, nil, 0, 0, "text")
	step("gone", nil, 0)
	s.Free(g)
	draw(s, g, 3, 0, "")
	step("let go of", nil, 0)
}

func BenchmarkSixels(b *testing.B) {
	im := sunset(1000, 700)
	b.Run("colors", func(b *testing.B) {
		for b.Loop() {
			newSixels(im, 256)
		}
	})
	s := newSixels(im, 256)
	b.Run("write", func(b *testing.B) {
		size := 0
		for b.Loop() {
			var out bytes.Buffer
			s.write(&out, im.Rect)
			size = out.Len()
		}
		b.ReportMetric(float64(size), "bytes")
	})
}

// device is a terminal's that keeps what is written to it.
type device struct {
	bytes.Buffer
	done chan struct{}
	// after is what came after the last picture.
	after string
}

func (d *device) Start() error        { return nil }
func (d *device) Stop() error         { return nil }
func (d *device) Drain() error        { close(d.done); return nil }
func (d *device) Close() error        { return nil }
func (d *device) NotifyResize(func()) {}
func (d *device) WindowSize() (tcell.WindowSize, error) {
	return tcell.WindowSize{Width: 20, Height: 6}, nil
}
func (d *device) Read([]byte) (int, error) { <-d.done; return 0, nil }

// written are the cells written since the last call.
func (d *device) written() map[image.Point]bool {
	out, at := map[image.Point]bool{}, image.Point{}
	if _, after, ok := strings.Cut(d.String(), "\x1b\\\x1b8"); ok {
		d.after = after
	}
	for _, m := range regexp.MustCompile(`\x1b\[(\d+);(\d+)H|\x1bP[^\x1b]*\x1b\\|\x1b\][^\x1b\x07]*(?:\x07|\x1b\\)|\x1b\[[?>=]?[\d;]*[ -/]*[@-~]|\x1b[()].|\x1b.|[\x00-\x1f]|.`).FindAllStringSubmatch(d.String(), -1) {
		switch {
		case m[1] != "":
			at.Y, _ = strconv.Atoi(m[1])
			at.X, _ = strconv.Atoi(m[2])
			at = at.Sub(image.Pt(1, 1))
		case m[0][0] >= ' ':
			out[at] = true
			at.X++
		}
	}
	d.Reset()
	return out
}

// Text drawn under a picture, as the chat is before what is open over it, does
// not wipe it with the next frame; gone, the picture leaves its cells to it.
func TestSixelsStayOverText(t *testing.T) {
	ti, err := tcell.LookupTerminfo("xterm")
	if err != nil {
		t.Fatal(err)
	}
	d := &device{done: make(chan struct{})}
	inner, err := tcell.NewTerminfoScreenFromTtyTerminfo(d, ti)
	if err != nil {
		t.Fatal(err)
	}
	if err := inner.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(inner.Fini)
	s := OnScreen(inner, nil)
	s.graphics = newGraphics(d, func() {})
	s.graphics.hear([]byte("\x1b[?62;4c\x1b[?62;4c"))
	g, err := s.Upload(sunset(80, 45), image.Pt(8, 3))
	if err != nil {
		t.Fatal(err)
	}
	frame := func(open bool) map[image.Point]bool {
		s.Clear()
		for y := range 6 {
			for x := range 20 {
				s.SetContent(x, y, 'x', nil, tcell.StyleDefault)
			}
		}
		for y := range 3 {
			for x := range 8 {
				if open {
					text, style := g.Cell(x, y)
					r := []rune(text)
					s.SetContent(5+x, 1+y, r[0], r[1:], style)
				}
			}
		}
		s.Show()
		return d.written()
	}
	area := image.Rect(5, 1, 13, 4)
	frame(true)
	// The row under it is written after it, for a terminal that wiped that.
	if row := d.after; !strings.Contains(row, strings.Repeat("x", 8)) || strings.Contains(row, strings.Repeat("x", 9)) {
		t.Errorf("after the picture comes %q", row)
	}
	for range 3 {
		for at := range frame(true) {
			if at.In(area) {
				t.Fatalf("the cell at %v is written over the picture", at)
			}
		}
	}
	after := frame(false)
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if !after[image.Pt(x, y)] {
				t.Fatalf("the cell at %d,%d keeps the picture", x, y)
			}
		}
	}
}

// reads gives what a terminal sends, a piece at a time.
type reads struct {
	tcell.Tty
	pieces []string
}

func (r *reads) Read(b []byte) (int, error) {
	n := copy(b, r.pieces[0])
	r.pieces = r.pieces[1:]
	return n, nil
}

// The answers are heard whole and are no keys, however they are cut; the keys
// about them stay.
func TestAnswersAreNoKeys(t *testing.T) {
	pieces := []string{"a\x1b[?62;1;4cb", "\x1b", "[C\x1b[?1;0", ";256S", "c\x1b[?", "2;0;800;480S\x1b[?63;", "4", "cd\x1b[1;2S", "\x1b[?62"}
	heard, keys := "", ""
	in := &tty{Tty: &reads{pieces: pieces}, heard: func(b []byte) { heard += string(b) }}
	for range pieces {
		b := make([]byte, 128)
		n, err := in.Read(b)
		if err != nil {
			t.Fatal(err)
		}
		keys += string(b[:n])
	}
	if want := "ab\x1b[Ccd\x1b[1;2S"; keys != want {
		t.Errorf("%q, want %q", keys, want)
	}
	if heard != strings.Join(pieces, "") {
		t.Errorf("heard %q", heard)
	}
}

// A picture over characters is painted once it has stood still, whatever else
// changes meanwhile, and as it moves they show at once.
func TestSixelsSettle(t *testing.T) {
	s, out, told := graphicsScreen(t)
	now := time.Unix(1000, 0)
	s.graphics.now = func() time.Time { return now }
	ticks := make(chan struct{}, 8)
	s.graphics.told = func() { ticks <- struct{}{} }
	s.graphics.hear([]byte("\x1b[?62;4c\x1b[?62;4c"))
	<-ticks
	_ = told
	g, err := s.Upload(sunset(80, 45), image.Pt(8, 3))
	if err != nil {
		t.Fatal(err)
	}
	rough := tcell.StyleDefault.Foreground(tcell.ColorRed)
	g.Over(func(column, row int) (string, tcell.Style) { return string(rune('a' + 8*row + column)), rough })
	frame := func(x, y int, words string) int {
		out.Reset()
		draw(s, g, x, y, words)
		return strings.Count(out.String(), "\x1bP")
	}
	shows := func(x, y int) {
		t.Helper()
		if r, _, style, _ := s.Screen.GetContent(x+1, y+1); r != 'j' || style != rough {
			t.Errorf("%q is where the picture is", r)
		}
	}
	for y := range 3 {
		if n := frame(4, y, ""); n != 0 {
			t.Fatal("painted while it moves")
		}
		shows(4, y)
		now = now.Add(settled / 2)
	}
	now = now.Add(-settled/2 + settled - 1)
	if frame(4, 2, "") != 0 {
		t.Error("painted too early")
	}
	select {
	case <-ticks:
	case <-time.After(10 * time.Second):
		t.Fatal("no frame is asked for")
	}
	now = now.Add(1)
	if frame(4, 2, "") != 1 {
		t.Error("not painted once it stands")
	}
	if frame(4, 2, "word") != 0 {
		t.Error("painted again where it stands")
	}
	if frame(4, 1, "") != 0 {
		t.Error("painted as it moves on")
	}
	shows(4, 1)
}
