// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"komarugram/internal/crash"
	"komarugram/pkg/litehtml"

	"gio-mw/defaults"
	"gio-mw/token"

	giofont "gioui.org/font"
	"gioui.org/op/paint"
	"gioui.org/text"
	"golang.org/x/image/math/fixed"
	_ "golang.org/x/image/webp"
)

// widgetBackend is what an HTML widget's renderer (pkg/litehtml) asks of
// the client: fonts and the widths of text, measured with the shaper and
// the fonts the client draws text with, so that what twidget lays out is
// what widgetPainter draws; and the widget's data: images, decoded as the
// client decodes a stranger's picture; and its canvases, drawn on the CPU
// (widget_canvas.go).
//
// Its methods are called on the renderer's goroutine, and the painter's
// reads on a window's: what they share is under mu. What the renderer asks
// has been bounded by pkg/litehtml; what this answers is bounded again here.
type widgetBackend struct {
	// dpr is the device pixels to the CSS px the renderer lays out for:
	// text is measured at the size it is drawn at.
	dpr float32

	mu     sync.Mutex
	next   int
	fonts  map[int]*widgetFont
	images map[int]*widgetImage
	// pixels are those of the images held, against maxWidgetImagePixels.
	pixels int
	// canvasBatches counts the canvas batches given, canvasTook the time
	// they took to draw.
	canvasBatches int
	canvasTook    time.Duration
	// canvasFailed counts the batches that panicked, and were dropped.
	canvasFailed int
	serial       uint64
	// canvases are the widget's canvases (widget_canvas.go), their pixels
	// together canvasPixels; canvasSerial changes with every batch drawn.
	canvases     map[int]*widgetCanvas
	canvasPixels int
	canvasSerial atomic.Uint64
	// What drawing a canvas reuses, on the renderer's goroutine only, and
	// the pictures it drew as premultiplied sRGB.
	scratch canvasScratch
	sources map[int]canvasSource
}

// widgetFont is a font a widget's document or canvas asked for.
type widgetFont struct {
	font giofont.Font
	// size is the font's size in CSS px.
	size float32
	// widths are the widths of texts measured in it, in CSS px.
	widths map[string]float32
}

// widgetImage is a widget's data: image, decoded.
type widgetImage struct {
	img *image.RGBA
	op  paint.ImageOp
	// serial tells this decoding from another of the same id.
	serial uint64
}

// The bounds of what a widget's backend holds. A widget is a page of at
// most 32 KB, its pictures are inlined in it, and profile 1 shows a data:
// image of at most 1024² (docs/HTML_WIDGETS.md, "Security"); a script can
// still make large ones of nothing, so all of a widget's together are
// bounded too.
const (
	maxWidgetImageSide   = 1024
	maxWidgetImagePixels = 4 * 1024 * 1024
	maxWidgetFonts       = 1024
	// maxWidgetWidths bounds the widths kept of a font: words repeat
	// across layouts, but a widget that types a counter would grow them.
	maxWidgetWidths = 4096
	// maxShapePx bounds the size text is shaped at, in pixels: Gio's
	// glyphs keep their size in 10 bits (text.GlyphID). Larger text is
	// shaped at this size and scaled; text smaller than minShapePx, whose
	// size Gio would round to 1/64 of a pixel, at that.
	maxShapePx = 512
	minShapePx = 8
	// widgetTextChunk is the longest text shaped at once to measure it;
	// a longer one is measured in parts.
	widgetTextChunk = 8 << 10
)

func newWidgetBackend(dpr float32) *widgetBackend {
	if !(dpr > 0 && dpr <= 16) {
		dpr = 1
	}
	return &widgetBackend{dpr: dpr, fonts: map[int]*widgetFont{}, images: map[int]*widgetImage{}, canvases: map[int]*widgetCanvas{}}
}

var _ litehtml.Backend = (*widgetBackend)(nil)

// widgetMeasure is the shaper the widgets' backends measure text with:
// one for all of them, made as a window's theme makes its own
// (defaults.NewShaper), and made anew when the fonts change. A shaper is not
// for two goroutines at once, and renderers run on goroutines of their own.
var widgetMeasure struct {
	mu        sync.Mutex
	version   uint64
	shaper    *text.Shaper
	typefaces token.TypefaceArray
}

// measuring runs fn with the widgets' shaper and the typefaces of the fonts
// of the moment.
func measuring(fn func(*text.Shaper, *token.TypefaceArray)) {
	widgetMeasure.mu.Lock()
	defer widgetMeasure.mu.Unlock()
	if v := defaults.FontsVersion(); widgetMeasure.shaper == nil || widgetMeasure.version != v {
		widgetMeasure.shaper, widgetMeasure.typefaces, widgetMeasure.version = defaults.NewShaper(), defaults.Typefaces(), v
	}
	fn(widgetMeasure.shaper, &widgetMeasure.typefaces)
}

// widgetTypeface is a CSS font-family list as a Gio typeface: the families
// named, in their order, with the generic ones and the names of the
// platforms' system fonts as the client's own text and code, as Telegram
// Desktop's backend resolves them (twidget's qt_backend.cpp). A family the
// system lacks is passed over, and the client's text comes last.
func widgetTypeface(families string, typefaces *token.TypefaceArray) giofont.Typeface {
	var b strings.Builder
	add := func(s string) {
		if b.Len() > 0 {
			b.WriteString(", ")
		}
		b.WriteString(s)
	}
	text, mono := string(typefaces[token.TypefaceDefault]), string(typefaces[token.TypefacePreformatted])
	for _, family := range splitFamilies(families) {
		switch strings.ToLower(family) {
		case "-apple-system", "blinkmacsystemfont", "system-ui", "ui-sans-serif", "sans-serif", "roboto", "inter",
			"helvetica", "helvetica neue", "segoe ui", "arial":
			add(text)
		case "monospace", "ui-monospace", "menlo", "sf mono", "consolas", "courier", "courier new":
			add(mono)
		case "serif", "ui-serif":
			add("serif")
		case "emoji", "apple color emoji", "segoe ui emoji", "noto color emoji", "ui-rounded", "cursive", "fantasy", "math", "fangsong":
			// Emoji are the client's own, from any family; the others have
			// no font of their own here.
		default:
			add(`"` + family + `"`)
		}
	}
	add(text)
	return giofont.Typeface(b.String())
}

// splitFamilies splits a font-family list, unquoting its names; a quote, a
// backslash or a control character is no part of a name Gio's parser takes.
func splitFamilies(families string) []string {
	var out []string
	for _, f := range strings.Split(families, ",") {
		f = strings.TrimSpace(f)
		f = strings.Trim(f, `"'`)
		f = strings.Map(func(r rune) rune {
			if r == '"' || r == '\'' || r == '\\' || r < ' ' || r == utf8.RuneError {
				return -1
			}
			return r
		}, f)
		if f = strings.TrimSpace(f); f != "" && len(out) < 32 {
			out = append(out, f)
		}
	}
	return out
}

// CreateFont makes a font of the client's shaper. Font features (tnum…)
// are not Gio's, and are left out.
func (b *widgetBackend) CreateFont(families string, size float32, weight int, italic bool, features string) (int, litehtml.FontMetrics) {
	if !(size > 0 && size <= 1<<14) {
		return 0, litehtml.FontMetrics{}
	}
	b.mu.Lock()
	full := len(b.fonts) >= maxWidgetFonts
	b.mu.Unlock()
	if full {
		return 0, litehtml.FontMetrics{}
	}
	f := &widgetFont{size: size, widths: map[string]float32{}}
	f.font.Weight = giofont.Weight(min(max(weight, 100), 900) - 400)
	if italic {
		f.font.Style = giofont.Italic
	}
	var m litehtml.FontMetrics
	measuring(func(shaper *text.Shaper, typefaces *token.TypefaceArray) {
		f.font.Typeface = widgetTypeface(families, typefaces)
		px, scale := shapeSize(size * b.dpr)
		// What a line of the font takes, by its own glyph for "0"; x by its
		// glyph's top.
		zero, ok := firstGlyph(shaper, f.font, px, "0")
		if ok {
			m.Ascent = fixedPx(zero.Ascent) * scale / b.dpr
			m.Descent = fixedPx(zero.Descent) * scale / b.dpr
			m.ZeroWidth = fixedPx(zero.Advance) * scale / b.dpr
		} else {
			m.Ascent, m.Descent, m.ZeroWidth = size*0.9, size*0.25, size*0.5
		}
		m.Height = m.Ascent + m.Descent
		if x, ok := firstGlyph(shaper, f.font, px, "x"); ok && x.Bounds.Min.Y < 0 {
			m.XHeight = -fixedPx(x.Bounds.Min.Y) * scale / b.dpr
		} else {
			m.XHeight = size / 2
		}
	})
	b.mu.Lock()
	defer b.mu.Unlock()
	b.next++
	b.fonts[b.next] = f
	return b.next, m
}

// shapeSize is the size, in pixels, text of px pixels is shaped at, and the
// scale from it to px.
func shapeSize(px float32) (float32, float32) {
	if !(px > 0) {
		return 1, 0
	}
	if px > maxShapePx {
		return maxShapePx, px / maxShapePx
	}
	if px < minShapePx {
		return minShapePx, px / minShapePx
	}
	return px, 1
}

func fixedPx(v fixed.Int26_6) float32 { return float32(v) / 64 }

func pxFixed(v float32) fixed.Int26_6 { return fixed.Int26_6(v*64 + 0.5) }

// widgetTextParams are the parameters a widget's text is shaped with, in
// the backend and in the painter alike: one line, its spaces kept at their
// widths (twidget measures words and the spaces between them apart).
func widgetTextParams(f giofont.Font, px float32) text.Parameters {
	return text.Parameters{Font: f, PxPerEm: pxFixed(px), MaxWidth: 1 << 24, DisableSpaceTrim: true, WrapPolicy: text.WrapWords}
}

// widgetLine is text as one line: twidget gives runs of a line, and Gio's
// shaper would break one at a line feed.
func widgetLine(s string) string {
	if strings.ContainsAny(s, "\r\n") {
		s = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s)
	}
	return s
}

func firstGlyph(shaper *text.Shaper, f giofont.Font, px float32, s string) (text.Glyph, bool) {
	shaper.LayoutString(widgetTextParams(f, px), s)
	g, ok := shaper.NextGlyph()
	for ok && g.Flags&text.FlagParagraphStart != 0 && g.Advance == 0 {
		g, ok = shaper.NextGlyph()
	}
	return g, ok
}

func (b *widgetBackend) DeleteFont(font int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.fonts, font)
}

func (b *widgetBackend) font(id int) *widgetFont {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.fonts[id]
}

// TextWidth is the advance of text in font, as widgetPainter draws it.
func (b *widgetBackend) TextWidth(font int, s string) float32 {
	b.mu.Lock()
	f := b.fonts[font]
	w, known := float32(0), false
	if f != nil {
		w, known = f.widths[s]
	}
	b.mu.Unlock()
	if f == nil || known {
		return w
	}
	px, scale := shapeSize(f.size * b.dpr)
	measuring(func(shaper *text.Shaper, _ *token.TypefaceArray) {
		line := widgetLine(s)
		for line != "" {
			part := line
			if len(part) > widgetTextChunk {
				cut := widgetTextChunk
				for cut > 0 && !utf8.RuneStart(part[cut]) {
					cut--
				}
				part = part[:max(cut, 1)]
			}
			line = line[len(part):]
			shaper.LayoutString(widgetTextParams(f.font, px), part)
			var adv fixed.Int26_6
			for g, ok := shaper.NextGlyph(); ok; g, ok = shaper.NextGlyph() {
				adv += g.Advance
			}
			w += fixedPx(adv)
		}
	})
	w = w * scale / b.dpr
	if len(s) <= 256 {
		b.mu.Lock()
		if len(f.widths) >= maxWidgetWidths {
			clear(f.widths)
		}
		f.widths[s] = w
		b.mu.Unlock()
	}
	return w
}

// LoadImage decodes a data: URL of a PNG, JPEG, GIF (its first frame) or
// WebP of at most 1024² with Go's decoders, as the client decodes a picture
// sent to it (chatmedia). Anything else is not an image.
func (b *widgetBackend) LoadImage(id int, u string) (float32, float32, bool) {
	data, ok := dataURL(u)
	if !ok {
		return 0, 0, false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxWidgetImageSide || cfg.Height > maxWidgetImageSide {
		return 0, 0, false
	}
	switch format {
	case "png", "jpeg", "gif", "webp":
	default:
		return 0, 0, false
	}
	n := cfg.Width * cfg.Height
	b.mu.Lock()
	old := b.images[id]
	room := b.pixels+n <= maxWidgetImagePixels
	b.mu.Unlock()
	if !room && old == nil {
		return 0, 0, false
	}
	var im image.Image
	// A decoder that panics on a stranger's picture is reported, and the
	// picture is not shown; the widget goes on.
	if crash.Guard("widget: image", func() { im, _, err = image.Decode(bytes.NewReader(data)) }) != nil || err != nil {
		return 0, 0, false
	}
	bounds := im.Bounds()
	if bounds.Dx() != cfg.Width || bounds.Dy() != cfg.Height {
		return 0, 0, false
	}
	// A picture of its own, which gioTexels rewrites.
	rgba := image.NewRGBA(image.Rectangle{Max: bounds.Size()})
	draw.Draw(rgba, rgba.Rect, im, bounds.Min, draw.Src)
	gioTexels(rgba)
	b.mu.Lock()
	defer b.mu.Unlock()
	if old := b.images[id]; old != nil {
		b.pixels -= old.img.Rect.Dx() * old.img.Rect.Dy()
	}
	if b.pixels+n > maxWidgetImagePixels {
		delete(b.images, id)
		return 0, 0, false
	}
	b.pixels += n
	b.serial++
	b.images[id] = &widgetImage{img: rgba, op: paint.NewImageOp(rgba), serial: b.serial}
	return float32(cfg.Width), float32(cfg.Height), true
}

// dataURL is the bytes of a data: URL, base64 or percent-encoded.
func dataURL(u string) ([]byte, bool) {
	if len(u) < 5 || !strings.EqualFold(u[:5], "data:") {
		return nil, false
	}
	header, payload, ok := strings.Cut(u[5:], ",")
	if !ok {
		return nil, false
	}
	if strings.HasSuffix(strings.ToLower(header), ";base64") {
		payload = strings.Map(func(r rune) rune {
			if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
				return -1
			}
			return r
		}, payload)
		if p, err := url.PathUnescape(payload); err == nil {
			payload = p
		}
		data, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			data, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(payload, "="))
		}
		return data, err == nil
	}
	data, err := url.PathUnescape(payload)
	return []byte(data), err == nil
}

func (b *widgetBackend) image(id int) *widgetImage {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.images[id]
}
