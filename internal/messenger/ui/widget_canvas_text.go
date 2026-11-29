// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"os"
	"sync"

	"komarugram/pkg/litehtml"

	"gio-mw/defaults"

	giofont "gioui.org/font"
	"gioui.org/font/opentype"
	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/fontscan"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
)

// A canvas's text is drawn into its bitmap on the CPU, so it needs its
// glyphs' outlines, which Gio's shaper keeps to itself. canvasFonts shapes
// it as Gio's shaper does, with the same library (go-text) and the same
// fonts: the Go fonts and the client's own first, in the order
// defaults.NewShaper loads them, then the system's, for the families of the
// font the backend made (widgetTypeface). What twidget measured with the
// client's shaper is what is drawn, to the glyph where both resolve the same
// face. Colour glyphs and the emoji pack's pictures are not outlines, and
// are left out.
var canvasFonts struct {
	mu      sync.Mutex
	version uint64
	made    bool
	fonts   *fontscan.FontMap
	shaper  shaping.HarfbuzzShaper
	// defaults are the collection's families, tried after those asked for.
	defaults []string
}

// maxCanvasGlyphs bounds the glyphs of one canvas text.
const maxCanvasGlyphs = 4096

type quietFonts struct{}

func (quietFonts) Printf(string, ...any) {}

// canvasTextOutline is the outline of text in f, its baseline at y = 0 from
// x = 0, in the text's px (y down), as a path to fill by the non-zero rule.
func canvasTextOutline(f giofont.Font, size float32, s string) litehtml.Geometry {
	var g litehtml.Geometry
	if s == "" || !(size > 0 && size <= 1<<14) {
		return g
	}
	canvasFonts.mu.Lock()
	defer canvasFonts.mu.Unlock()
	if v := defaults.FontsVersion(); !canvasFonts.made || canvasFonts.version != v {
		fm := fontscan.NewFontMap(quietFonts{})
		if dir, err := os.UserCacheDir(); err == nil {
			_ = fm.UseSystemFonts(dir)
		}
		var families []string
		for _, ff := range defaults.Collection() {
			desc := opentype.FontToDescription(ff.Font)
			if face := ff.Face.Face(); face != nil {
				fm.AddFace(face, fontscan.Location{File: fmt.Sprint(desc)}, desc)
				families = append(families, string(ff.Font.Typeface))
			}
		}
		canvasFonts.fonts, canvasFonts.defaults, canvasFonts.version, canvasFonts.made = fm, families, v, true
	}
	families := canvasFonts.defaults
	if names := splitFamilies(string(f.Typeface)); len(names) > 0 {
		families = append(names, families...)
	}
	fm := canvasFonts.fonts
	fm.SetQuery(fontscan.Query{Families: families, Aspect: opentype.FontToDescription(f).Aspect})
	runes := []rune(s)
	if len(runes) > maxCanvasGlyphs {
		runes = runes[:maxCanvasGlyphs]
	}
	ppem := fixed.Int26_6(size * 64)
	var pen fixed.Int26_6
	glyphs := 0
	for start := 0; start < len(runes); {
		face := fm.ResolveFace(runes[start])
		end := start + 1
		for end < len(runes) && fm.ResolveFace(runes[end]) == face {
			end++
		}
		if face == nil {
			pen += ppem / 2 * fixed.Int26_6(end-start)
			start = end
			continue
		}
		out := canvasFonts.shaper.Shape(shaping.Input{
			Text: runes, RunStart: start, RunEnd: end, Direction: di.DirectionLTR, Face: face, Size: ppem,
			Script: language.LookupScript(runes[start]), Language: language.DefaultLanguage(),
		})
		scale := size / float32(max(face.Upem(), 1))
		for _, gl := range out.Glyphs {
			if glyphs++; glyphs > maxCanvasGlyphs {
				break
			}
			var outline font.GlyphOutline
			switch d := face.GlyphData(gl.GlyphID).(type) {
			case font.GlyphOutline:
				outline = d
			case font.GlyphSVG:
				outline = d.Outline
			}
			x0 := fixedPx(pen + gl.XOffset)
			y0 := -fixedPx(gl.YOffset)
			open := false
			for _, seg := range outline.Segments {
				pt := func(i int) (float32, float32) {
					return x0 + seg.Args[i].X*scale, y0 - seg.Args[i].Y*scale
				}
				switch seg.Op {
				case ot.SegmentOpMoveTo:
					if open {
						g.Ops = append(g.Ops, litehtml.Close)
					}
					x, y := pt(0)
					g.Ops, g.Points, open = append(g.Ops, litehtml.Move), append(g.Points, x, y), true
				case ot.SegmentOpLineTo:
					x, y := pt(0)
					g.Ops, g.Points = append(g.Ops, litehtml.Line), append(g.Points, x, y)
				case ot.SegmentOpQuadTo:
					x1, y1 := pt(0)
					x2, y2 := pt(1)
					g.Ops, g.Points = append(g.Ops, litehtml.Quad), append(g.Points, x1, y1, x2, y2)
				case ot.SegmentOpCubeTo:
					x1, y1 := pt(0)
					x2, y2 := pt(1)
					x3, y3 := pt(2)
					g.Ops, g.Points = append(g.Ops, litehtml.Cubic), append(g.Points, x1, y1, x2, y2, x3, y3)
				}
			}
			if open {
				g.Ops = append(g.Ops, litehtml.Close)
			}
			pen += gl.XAdvance
		}
		start = end
	}
	return g
}
