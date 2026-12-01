// SPDX-License-Identifier: Unlicense OR MIT

// Command widget-render lays out an HTML widget with pkg/litehtml, the
// renderer of Telegram's clients (twidget) in WebAssembly, and writes the
// display list it paints.
//
// A widget's .html is run by pkg/widget, its script and Telegram's DOM shim
// in one engine and the validator in another, with the renderer as its
// Layout: what the validator passes is laid out, and the script's layout
// queries are answered from it. After -settle of the widget's life it is
// painted, and what the renderer was sent is written as an ops log too.
//
// An ops log is the host → renderer messages of widget-sandbox's protocol as
// a JSON array, as this tool writes them and as widget-sandbox's harness
// does:
//
//	corepack pnpm tsx packages/core/scripts/sandbox-node.ts widget.html --ops-file widget.ops.json
//
// that is the theme, the safe area, then every batch of ops the validator
// passed. A log is replayed into a renderer and painted.
//
// Each file given becomes a .displaylist.json beside it, or in -o: the
// messages the renderer answered, the widget's size, the display list as
// pkg/litehtml checked it, and the time each took.
//
//	go run ./cmd/widget-render [-width 400] [-dpr 1] [-dark] [-html] [-settle 1.5s] [-o dir] widget.html|log.json...
//
// Text is measured with the Go fonts (golang.org/x/image/font/gofont), and
// images are sized, not decoded: the display list is the renderer's, not
// a painter's.
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"komarugram/pkg/litehtml"
	"komarugram/pkg/widget"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gobolditalic"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	_ "golang.org/x/image/webp"
)

func main() {
	width := flag.Float64("width", 400, "the bubble's width in CSS px")
	dpr := flag.Float64("dpr", 1, "device pixels to the CSS px")
	dark := flag.Bool("dark", false, "the dark theme")
	html := flag.Bool("html", false, "also write the document the renderer built, as .html")
	out := flag.String("o", "", "the directory to write into; beside each file by default")
	settle := flag.Duration("settle", 1500*time.Millisecond, "how long a widget runs after it loaded, before it is painted")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: widget-render [-width px] [-dpr n] [-dark] [-html] [-settle d] [-o dir] widget.html|log.json...")
		os.Exit(2)
	}
	ctx := context.Background()
	started := time.Now()
	rt, err := litehtml.NewRuntime(ctx, litehtml.DefaultLimits)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer rt.Close(ctx)
	fmt.Fprintf(os.Stderr, "the renderer compiled in %v\n", time.Since(started).Round(time.Millisecond))
	o := options{dir: *out, width: *width, dpr: *dpr, dark: *dark, html: *html, settle: *settle}
	failed := false
	for _, path := range flag.Args() {
		if strings.HasSuffix(strings.ToLower(path), ".html") && o.widgets == nil {
			started := time.Now()
			if o.widgets, err = widget.NewRuntime(ctx); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			defer o.widgets.Close(ctx)
			fmt.Fprintf(os.Stderr, "the engines compiled in %v\n", time.Since(started).Round(time.Millisecond))
		}
		if err := render(ctx, rt, path, o); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", path, err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

type options struct {
	dir        string
	width, dpr float64
	dark, html bool
	settle     time.Duration
	widgets    *widget.Runtime
}

// result is what is written of a widget or a log.
type result struct {
	Log      string            `json:"log"`
	Width    int               `json:"width"`
	Height   int               `json:"height"`
	Messages []json.RawMessage `json:"messages"`
	// Of a widget run: the queries of its script the renderer answered, why
	// it stopped, the errors of its console.
	Queries int      `json:"queries,omitempty"`
	Died    string   `json:"died,omitempty"`
	Errors  []string `json:"errors,omitempty"`
	// BootMs is a widget's boot, to its load: the engines started, its
	// script run, its ops validated and laid out.
	BootMs float64 `json:"bootMs,omitempty"`
	// Milliseconds: the instance made, the messages given (a widget's boot
	// and life), the paint.
	StartMs  float64              `json:"startMs"`
	ReplayMs float64              `json:"replayMs"`
	PaintMs  float64              `json:"paintMs"`
	Canvases int                  `json:"canvasBatches"`
	MemoryMB float64              `json:"memoryMB"`
	Display  litehtml.DisplayList `json:"displayList"`
}

// recorder is the renderer's Layout, keeping what the renderer is sent and
// what it answers.
type recorder struct {
	*litehtml.Layout
	mu       sync.Mutex
	log, got []json.RawMessage
}

func (r *recorder) Send(msg string) ([]string, error) {
	out, err := r.Layout.Send(msg)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = append(r.log, json.RawMessage(msg))
	for _, m := range out {
		r.got = append(r.got, json.RawMessage(m))
	}
	return out, err
}

func render(ctx context.Context, rt *litehtml.Runtime, path string, o options) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	b := newBackend()
	started := time.Now()
	r, err := rt.NewRenderer(ctx, b, o.width, o.dpr, o.dark)
	if err != nil {
		return err
	}
	defer r.Close(ctx)
	res := result{Log: filepath.Base(path), Messages: []json.RawMessage{}}
	res.StartMs = ms(time.Since(started))
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	name = strings.TrimSuffix(name, ".ops")
	dir := o.dir
	if dir == "" {
		dir = filepath.Dir(path)
	}
	started = time.Now()
	if o.widgets != nil && strings.HasSuffix(strings.ToLower(path), ".html") {
		if err := boot(ctx, r, string(data), o, &res, filepath.Join(dir, name+".ops.json")); err != nil {
			return err
		}
	} else {
		var log []json.RawMessage
		if err := json.Unmarshal(data, &log); err != nil {
			return fmt.Errorf("not an ops log: %w", err)
		}
		for _, m := range log {
			got, err := r.Receive(ctx, m)
			if err != nil {
				return err
			}
			for _, g := range got {
				res.Messages = append(res.Messages, g.Raw)
			}
		}
	}
	res.ReplayMs = ms(time.Since(started))
	started = time.Now()
	if res.Display, err = r.Paint(ctx); err != nil {
		return err
	}
	res.PaintMs = ms(time.Since(started))
	if res.Width, res.Height, err = r.Size(ctx); err != nil {
		return err
	}
	res.Canvases = b.canvasBatches
	res.MemoryMB = float64(r.Memory()) / (1 << 20)
	encoded, err := json.MarshalIndent(res, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, name+".displaylist.json"), encoded, 0o644); err != nil {
		return err
	}
	if o.html {
		doc, err := r.HTML(ctx)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, name+".html"), []byte(doc), 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("%s: %d × %d, %d commands, %d messages, %d queries; laid out in %.1f ms, painted in %.1f ms, %.1f MB%s\n",
		res.Log, res.Width, res.Height, len(res.Display), len(res.Messages), res.Queries, res.ReplayMs, res.PaintMs, res.MemoryMB, status(res))
	return nil
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// boot runs a widget's HTML with r as its renderer for o.settle after it
// loaded, and writes what r was sent as an ops log at logPath.
func boot(ctx context.Context, r *litehtml.Renderer, html string, o options, res *result, logPath string) error {
	rec := &recorder{Layout: litehtml.NewLayout(ctx, r)}
	cfg := widget.DefaultConfig()
	cfg.Width, cfg.DPR = o.width, o.dpr
	if o.dark {
		cfg.Theme = "dark"
	}
	h, err := o.widgets.NewHost(ctx, html, cfg, rec)
	if err != nil {
		return err
	}
	started := time.Now()
	h.Start()
	loaded := h.WaitLoaded(time.Minute)
	res.BootMs = ms(time.Since(started))
	if loaded {
		time.Sleep(o.settle)
	}
	// What the widget did, before Close makes it "terminated".
	record := h.Record()
	h.Close()
	<-h.Engine().Done()
	if !loaded {
		return errors.New("not loaded in a minute")
	}
	res.Queries, res.Died = len(record.Queries), record.Died
	for _, l := range record.Logs {
		if l.Level == "error" {
			res.Errors = append(res.Errors, l.Text)
		}
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	res.Messages = append(res.Messages, rec.got...)
	log, err := json.Marshal(rec.log)
	if err != nil {
		return err
	}
	return os.WriteFile(logPath, log, 0o644)
}

func status(r result) string {
	s := ""
	if r.BootMs > 0 {
		s += fmt.Sprintf("; booted in %.0f ms", r.BootMs)
	}
	if r.Died != "" {
		s += "; stopped: " + r.Died
	}
	if len(r.Errors) > 0 {
		s += fmt.Sprintf("; %d errors", len(r.Errors))
	}
	return s
}

// backend is a litehtml.Backend of the Go fonts.
type backend struct {
	mu            sync.Mutex
	next          int
	faces         map[int]font.Face
	canvasBatches int
}

func newBackend() *backend { return &backend{faces: map[int]font.Face{}} }

var fonts struct {
	sync.Once
	regular, bold, italic, boldItalic, mono *opentype.Font
}

func loadFonts() {
	parse := func(b []byte) *opentype.Font {
		f, err := opentype.Parse(b)
		if err != nil {
			panic(err)
		}
		return f
	}
	fonts.regular, fonts.bold, fonts.italic = parse(goregular.TTF), parse(gobold.TTF), parse(goitalic.TTF)
	fonts.boldItalic, fonts.mono = parse(gobolditalic.TTF), parse(gomono.TTF)
}

func (b *backend) CreateFont(families string, size float32, weight int, italic bool, features string) (int, litehtml.FontMetrics) {
	fonts.Do(loadFonts)
	f := fonts.regular
	switch {
	case strings.Contains(families, "monospace"):
		f = fonts.mono
	case weight >= 600 && italic:
		f = fonts.boldItalic
	case weight >= 600:
		f = fonts.bold
	case italic:
		f = fonts.italic
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: float64(size), DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return 0, litehtml.FontMetrics{}
	}
	m := face.Metrics()
	zero, _ := face.GlyphAdvance('0')
	b.mu.Lock()
	defer b.mu.Unlock()
	b.next++
	b.faces[b.next] = face
	return b.next, litehtml.FontMetrics{
		Ascent: px(m.Ascent), Descent: px(m.Descent), Height: px(m.Height),
		XHeight: px(m.XHeight), ZeroWidth: px(zero),
	}
}

func px[T ~int32](v T) float32 { return float32(v) / 64 }

func (b *backend) DeleteFont(id int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if f := b.faces[id]; f != nil {
		f.Close()
		delete(b.faces, id)
	}
}

func (b *backend) TextWidth(id int, text string) float32 {
	b.mu.Lock()
	face := b.faces[id]
	b.mu.Unlock()
	if face == nil {
		return 0
	}
	return px(font.MeasureString(face, text))
}

// maxImageSide is the largest image a widget may show (docs/HTML_WIDGETS.md).
const maxImageSide = 1024

func (b *backend) LoadImage(id int, url string) (float32, float32, bool) {
	header, payload, ok := strings.Cut(url, ",")
	if !ok || !strings.HasPrefix(header, "data:image/") || !strings.HasSuffix(header, ";base64") {
		return 0, 0, false
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return 0, 0, false
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > maxImageSide || config.Height > maxImageSide {
		return 0, 0, false
	}
	return float32(config.Width), float32(config.Height), true
}

func (b *backend) CanvasRun(id, w, h int, ops []litehtml.CanvasOp) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.canvasBatches++
}

func (b *backend) CanvasRead(id, x, y, w, h int, rgba []byte) bool { return false }
func (b *backend) CanvasRelease(id int)                            {}
