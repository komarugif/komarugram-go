// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"komarugram/pkg/litehtml"
	"komarugram/pkg/widget"

	"gio-mw/defaults"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
)

// TestRenderWidgets draws HTML widgets as the client will, booted through
// pkg/widget and laid out by pkg/litehtml with the client's fonts, painted
// by widgetPainter, light and dark, into WIDGET_PNG_DIR:
//
//	WIDGET_PNG_DIR=/tmp/widgets KOMARUGRAM_WIDGET_JS=<widget-sandbox>/packages/desktop/WidgetJS \
//		go test ./internal/messenger/ui -run RenderWidgets
//
// The visual widgets of widget-sandbox's conformance set, from the checkout
// KOMARUGRAM_WIDGET_JS points into, are drawn at its reference width (390
// CSS px, at 2 device pixels to one) each beside its reference picture,
// Chromium's (refs/visual); the widgets of testdata/widgets, ours, draw what
// the set leaves out. WIDGET_ONLY limits them to names that hold it. The
// timings of each are logged, and written to timings.txt.
func TestRenderWidgets(t *testing.T) {
	dir := os.Getenv("WIDGET_PNG_DIR")
	if dir == "" {
		t.Skip("set WIDGET_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	type case_ struct {
		name, html string
		// refs are the reference pictures by theme.
		refs map[string]string
		// safe is the content safe area the widget is drawn with.
		safe widget.SafeArea
	}
	var cases []case_
	if js := os.Getenv("KOMARUGRAM_WIDGET_JS"); js != "" {
		conformance := filepath.Join(js, "..", "..", "conformance")
		files, _ := filepath.Glob(filepath.Join(conformance, "visual", "*.html"))
		for _, f := range files {
			name := strings.TrimSuffix(filepath.Base(f), ".html")
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			c := case_{name: name, html: string(data), refs: map[string]string{}, safe: conformanceSafeArea(string(data))}
			for _, theme := range []string{"light", "dark"} {
				ref := filepath.Join(conformance, "refs", "visual", name+".png")
				if theme == "dark" {
					ref = filepath.Join(conformance, "refs", "visual", name+".dark.png")
				}
				if _, err := os.Stat(ref); err == nil {
					c.refs[theme] = ref
				}
			}
			cases = append(cases, c)
		}
		// The compat corpus's canvases, which have no reference pictures:
		// what they draw is in their scripts.
		compat, _ := filepath.Glob(filepath.Join(js, "..", "..", "..", "corpus", "compat", "canvas-*.html"))
		for _, f := range compat {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			cases = append(cases, case_{name: "compat-" + strings.TrimSuffix(filepath.Base(f), ".html"), html: string(data)})
		}
	} else {
		t.Log("KOMARUGRAM_WIDGET_JS is not set: no conformance set")
	}
	ours, _ := filepath.Glob(filepath.Join("testdata", "widgets", "*.html"))
	images := testWidgetImages(t)
	for _, f := range ours {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		html := string(data)
		for k, v := range images {
			html = strings.ReplaceAll(html, "{{"+k+"}}", v)
		}
		cases = append(cases, case_{name: "ours-" + strings.TrimSuffix(filepath.Base(f), ".html"), html: html})
	}
	if only := os.Getenv("WIDGET_ONLY"); only != "" {
		kept := cases[:0]
		for _, c := range cases {
			if strings.Contains(c.name, only) {
				kept = append(kept, c)
			}
		}
		cases = kept
	}

	ctx := context.Background()
	widgets, err := widget.NewRuntime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer widgets.Close(ctx)
	renderers, err := litehtml.NewRuntime(ctx, litehtml.DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	defer renderers.Close(ctx)
	shaper := defaults.NewShaper()

	var log strings.Builder
	for _, c := range cases {
		for _, theme := range []string{"light", "dark"} {
			got, tm, err := renderTestWidget(ctx, widgets, renderers, shaper, c.html, theme, c.safe)
			if err != nil {
				t.Errorf("%s, %s: %v", c.name, theme, err)
				continue
			}
			line := fmt.Sprintf("%-28s %-5s %s", c.name, theme, tm)
			t.Log(line)
			log.WriteString(line + "\n")
			var ref image.Image
			if path := c.refs[theme]; path != "" {
				if ref, err = readPNG(path); err != nil {
					t.Fatal(err)
				}
			}
			name := c.name
			if theme == "dark" {
				name += ".dark"
			}
			if err := writePNG(filepath.Join(dir, name+".png"), besides(got, ref)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "timings.txt"), []byte(log.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// widgetTimings are what drawing a widget took.
type widgetTimings struct {
	commands, w, h int
	// boot is from the widget's start to its load; list the renderer's
	// paint, the display list.
	boot, list time.Duration
	// record is the painter putting the list into ops, the first time;
	// again the mean of ten times after, its rasters, the pictures drawn
	// off the frame and the shaper's caches kept.
	record, again time.Duration
	// offscreen is the time of the pictures drawn off the frame, jobs
	// how many.
	offscreen time.Duration
	jobs      int
	// first is the GPU's first frame of it, uploads included; frame a
	// frame after, as each frame the list is drawn in while it is the same.
	first, frame time.Duration
	rasters      int
	// canvas is the time the canvases' batches took to draw, batches how
	// many there were.
	canvas  time.Duration
	batches int
}

func (t widgetTimings) String() string {
	ms := func(d time.Duration) string { return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 2, 64) }
	return fmt.Sprintf("%3d×%-3d %4d commands, boot %6s ms, list %5s ms, record %6s ms (again %5s), GPU frame %6s ms first, %5s after, %d rasters, %d off the frame in %s ms, %d canvas batches in %s ms",
		t.w, t.h, t.commands, ms(t.boot), ms(t.list), ms(t.record), ms(t.again), ms(t.first), ms(t.frame), t.rasters, t.jobs, ms(t.offscreen), t.batches, ms(t.canvas))
}

// The width and the device pixels to the CSS px of the conformance set's
// reference pictures.
const (
	testWidgetWidth = 390
	testWidgetDPR   = 2
)

// renderTestWidget boots a widget at the reference width in a theme, as the
// client will, paints it and draws it on the GPU.
func renderTestWidget(ctx context.Context, widgets *widget.Runtime, renderers *litehtml.Runtime, shaper *text.Shaper, html, theme string, safe widget.SafeArea) (*image.RGBA, widgetTimings, error) {
	var tm widgetTimings
	b := newWidgetBackend(testWidgetDPR)
	r, err := renderers.NewRenderer(ctx, b, testWidgetWidth, testWidgetDPR, theme == "dark")
	if err != nil {
		return nil, tm, err
	}
	defer r.Close(ctx)
	cfg := widget.DefaultConfig()
	cfg.Width, cfg.DPR, cfg.Theme, cfg.SafeArea = testWidgetWidth, testWidgetDPR, theme, safe
	h, err := widgets.NewHost(ctx, html, cfg, litehtml.NewLayout(ctx, r))
	if err != nil {
		return nil, tm, err
	}
	started := time.Now()
	h.Start()
	loaded := h.WaitLoaded(time.Minute)
	tm.boot = time.Since(started)
	if loaded {
		// The widget's timers after its load: the harness of the set
		// settles 60 ms, then draws.
		time.Sleep(400 * time.Millisecond)
	}
	rec := h.Record()
	h.Close()
	<-h.Engine().Done()
	if !loaded {
		return nil, tm, fmt.Errorf("not loaded: %s", rec.Died)
	}
	if rec.Died != "" && rec.Died != "terminated" {
		return nil, tm, fmt.Errorf("stopped: %s", rec.Died)
	}
	started = time.Now()
	list, err := r.Paint(ctx)
	tm.list = time.Since(started)
	if err != nil {
		return nil, tm, err
	}
	w, hh, err := r.Size(ctx)
	if err != nil {
		return nil, tm, err
	}
	vars, err := r.ThemeVariables(ctx)
	if err != nil {
		return nil, tm, err
	}
	tm.commands, tm.w, tm.h = len(list), w, hh
	under := cssColor(vars["--tg-theme-bg-color"])

	p := newWidgetPainter(b)
	size := image.Pt(w*testWidgetDPR, hh*testWidgetDPR)
	opt := widgetPaint{Scale: testWidgetDPR, Size: f32.Pt(float32(w), float32(hh)), Under: under}
	record := func() (*op.Ops, time.Duration) {
		ops := new(op.Ops)
		paint.FillShape(ops, under, clip.Rect{Max: size}.Op())
		started := time.Now()
		p.paint(ops, shaper, list, opt)
		return ops, time.Since(started)
	}
	_, tm.record = record()
	// What is drawn off the frame comes, and is drawn then.
	for deadline := time.Now().Add(10 * time.Second); p.pending() && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	ops, _ := record()
	const again = 10
	for range again {
		_, d := record()
		tm.again += d / again
	}
	tm.rasters = len(p.cache.entries)
	tm.jobs, tm.offscreen = p.jobs.done, p.jobs.took
	p.backend.mu.Lock()
	tm.batches, tm.canvas = p.backend.canvasBatches, p.backend.canvasTook
	p.backend.mu.Unlock()
	img, first, frame, err := drawFrames(ops, size)
	if err != nil {
		return nil, tm, err
	}
	tm.first, tm.frame = first, frame
	return img, tm, nil
}

// drawFrames draws ops in a headless GPU context, the first frame and ten
// after it, and answers the picture, the first frame's time and the
// median's of the others.
func drawFrames(ops *op.Ops, size image.Point) (*image.RGBA, time.Duration, time.Duration, error) {
	snapshots.Lock()
	defer snapshots.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	win, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		return nil, 0, 0, err
	}
	defer win.Release()
	img := image.NewRGBA(image.Rectangle{Max: size})
	var times []time.Duration
	for range 11 {
		started := time.Now()
		if err := win.Frame(ops); err != nil {
			return nil, 0, 0, err
		}
		// A frame is done when its pixels can be read.
		if err := win.Screenshot(img); err != nil {
			return nil, 0, 0, err
		}
		times = append(times, time.Since(started))
	}
	rest := times[1:]
	sort.Slice(rest, func(i, j int) bool { return rest[i] < rest[j] })
	return img, times[0], rest[len(rest)/2], nil
}

// conformanceSafeArea is the content safe area a widget of the conformance
// set is drawn with: its header's, as the reference pictures were (the time
// over its corner, which the client draws, is not drawn here).
func conformanceSafeArea(html string) widget.SafeArea {
	const mark = "<!-- conformance "
	at := strings.Index(html, mark)
	if at < 0 {
		return widget.SafeArea{}
	}
	head, _, _ := strings.Cut(html[at+len(mark):], " -->")
	var h struct {
		SafeArea widget.SafeArea `json:"safeArea"`
	}
	if json.Unmarshal([]byte(head), &h) != nil {
		return widget.SafeArea{}
	}
	return h.SafeArea
}

// cssColor reads #rrggbb, white otherwise.
func cssColor(s string) color.NRGBA {
	s = strings.TrimSpace(s)
	if len(s) == 7 && s[0] == '#' {
		if v, err := strconv.ParseUint(s[1:], 16, 32); err == nil {
			return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
		}
	}
	return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
}

// besides puts ours on the left and the reference, when there is one, on
// the right, on grey.
func besides(ours, ref image.Image) *image.RGBA {
	const gap = 16
	w, h := ours.Bounds().Dx(), ours.Bounds().Dy()
	if ref != nil {
		w += gap + ref.Bounds().Dx()
		h = max(h, ref.Bounds().Dy())
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Rect, image.NewUniform(color.RGBA{R: 128, G: 128, B: 128, A: 255}), image.Point{}, draw.Src)
	draw.Draw(out, ours.Bounds().Sub(ours.Bounds().Min), ours, ours.Bounds().Min, draw.Src)
	if ref != nil {
		at := image.Pt(ours.Bounds().Dx()+gap, 0)
		draw.Draw(out, ref.Bounds().Sub(ref.Bounds().Min).Add(at), ref, ref.Bounds().Min, draw.Src)
	}
	return out
}

func readPNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

func writePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

// testWidgetImages are the pictures our widgets show, as data: URLs: a PNG
// ring with transparency, a JPEG of a photo's colours, a GIF of two frames,
// and a PNG wider than a widget may show.
func testWidgetImages(t *testing.T) map[string]string {
	t.Helper()
	encode := func(mime string, enc func(*bytes.Buffer) error) string {
		var buf bytes.Buffer
		if err := enc(&buf); err != nil {
			t.Fatal(err)
		}
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	}
	ring := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for y := range 48 {
		for x := range 48 {
			d := math.Hypot(float64(x)-23.5, float64(y)-23.5)
			if d > 12 && d < 22 {
				a := min(d-12, 22-d, 1)
				ring.SetNRGBA(x, y, color.NRGBA{R: uint8(60 + 4*x), G: 70, B: uint8(230 - 4*y), A: uint8(255 * a)})
			}
		}
	}
	photo := image.NewRGBA(image.Rect(0, 0, 96, 64))
	for y := range 64 {
		for x := range 96 {
			sky := y < 36
			c := color.RGBA{R: uint8(90 + y), G: uint8(150 + y), B: 230, A: 255}
			if !sky {
				c = color.RGBA{R: uint8(60 + x/3), G: uint8(140 - y/2), B: 60, A: 255}
			}
			if math.Hypot(float64(x)-70, float64(y)-16) < 9 {
				c = color.RGBA{R: 255, G: 220, B: 90, A: 255}
			}
			photo.SetRGBA(x, y, c)
		}
	}
	anim := &gif.GIF{}
	for f := range 2 {
		pal := image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{color.RGBA{R: 255, G: 255, B: 255, A: 255}, color.RGBA{R: 204, G: 51, B: 51, A: 255}, color.RGBA{R: 51, G: 102, B: 204, A: 255}})
		for y := range 8 {
			for x := range 8 {
				if (x+y+f)%2 == 0 {
					pal.SetColorIndex(x, y, uint8(1+f))
				}
			}
		}
		anim.Image = append(anim.Image, pal)
		anim.Delay = append(anim.Delay, 50)
	}
	wide := image.NewNRGBA(image.Rect(0, 0, 1025, 1))
	return map[string]string{
		"ring":  encode("image/png", func(b *bytes.Buffer) error { return png.Encode(b, ring) }),
		"photo": encode("image/jpeg", func(b *bytes.Buffer) error { return jpeg.Encode(b, photo, &jpeg.Options{Quality: 85}) }),
		"anim":  encode("image/gif", func(b *bytes.Buffer) error { return gif.EncodeAll(b, anim) }),
		"wide":  encode("image/png", func(b *bytes.Buffer) error { return png.Encode(b, wide) }),
	}
}
