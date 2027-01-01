// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// Media narrower than their bubble take it all across, whatever makes it
// wide, and a skeleton shows them so; the row stays as high as its profile,
// of the media alone, tells (TestProfilePredictsTheRow).
func TestMediaFillTheirBubble(t *testing.T) {
	long := strings.Repeat("A caption long enough to make the bubble wider than what is over it. ", 12)
	photo := func(w, h int) *model.MessageMedia {
		return &model.MessageMedia{ID: "photo/p", MIMEType: "image/jpeg", Width: w, Height: h}
	}
	album := make([]model.Message, 3)
	for i := range album {
		album[i] = model.Message{Key: model.MessageKey{ChatID: 1, MessageID: model.MessageID(950 + i)}, Kind: model.MessagePhoto, Media: photo(1280, 720+300*i), ContentRevision: 1}
	}
	// The caption of an album is its part's.
	album[0].Text = long
	for name, m := range map[string]model.Message{
		"caption":  {Kind: model.MessagePhoto, Media: photo(720, 1600), Text: long},
		"wide":     {Kind: model.MessageVideo, Media: photo(1280, 720), Text: long},
		"gif":      {Kind: model.MessageGIF, Media: photo(300, 600), Text: long},
		"album":    {Kind: model.MessagePhoto, Attachments: album},
		"buttons":  {Kind: model.MessagePhoto, Media: photo(300, 1600), Buttons: [][]model.MessageButton{{{Kind: "url", Text: "A button wider than the photo over it is", URL: "https://example.com"}}}},
		"comments": {Kind: model.MessagePhoto, Media: photo(200, 1600), Post: true, CommentsOpen: true, Comments: 12345},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMenuHarness(t, nil)
			h.page.openComments = func(model.Message) {}
			m.Key, m.ContentRevision, m.Outgoing = model.MessageKey{ChatID: 1, MessageID: 900}, 7, name != "comments"
			gtx := layout.Context{Ops: new(op.Ops), Now: h.now, Constraints: layout.Constraints{Max: image.Pt(900, 1<<20)}, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
			wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
			h.page.row(gtx, m, false, 0, localization.For("en"), false)
			r := h.page.rows[900]
			natural, _ := r.edgeMediaSize(gtx.Metric, &m, 900)
			want := r.bodySize.X - 2*int(mediaInset)
			if r.fill != want || r.fill <= natural.X {
				t.Fatalf("the media, %v of themselves, are %d px wide in a bubble of %d", natural, r.fill, r.bodySize.X)
			}
			if name == "buttons" {
				// Its height is beyond a profile.
				return
			}
			h = newMenuHarness(t, nil)
			h.page.openComments = func(model.Message) {}
			s := skeletonOf(t, h, m)
			shape, _ := h.page.shapeOf(s, true)
			for _, b := range shape.bars {
				if b.kind == barBlock {
					if got := shape.bubble.X - 2*int(mediaInset); b.rect.Dx() != got {
						t.Fatalf("the skeleton's media are %d px wide, want %d", b.rect.Dx(), got)
					}
					return
				}
			}
			t.Fatal("the skeleton shows no media")
		})
	}
}

// An album widened keeps its rows, its gaps and its edges.
func TestWidenedAlbumFillsItsWidth(t *testing.T) {
	metric := unit.Metric{PxPerDp: 1, PxPerSp: 1}
	sizes := []image.Point{{1280, 720}, {720, 1280}, {1000, 1000}, {900, 600}, {600, 900}}
	tiles, album := albumTiles(metric, 900, sizes, nil)
	gap := int(albumGap)
	for to := album.X; to < 700; to += 7 {
		for i := 0; i < len(tiles); {
			first := widenTile(tiles[i], album.X, to, gap)
			last, n := first, 1
			if i+1 < len(tiles) && tiles[i+1].Min.Y == tiles[i].Min.Y {
				last, n = widenTile(tiles[i+1], album.X, to, gap), 2
				if last.Min.X-first.Max.X != gap {
					t.Fatalf("at %d the gap is %d", to, last.Min.X-first.Max.X)
				}
			}
			if first.Min.X != 0 || last.Max.X != to || first.Dy() != tiles[i].Dy() {
				t.Fatalf("at %d a row is %v to %v", to, first, last)
			}
			i += n
		}
	}
}

// A picture is in the middle of a wider tile, as large as of itself; one that
// was cropped shows more first, and one the tile is barely wider than fills it.
func TestTilePicture(t *testing.T) {
	for _, c := range []struct {
		name          string
		media         image.Point
		natural, size image.Point
		crop          bool
		want          image.Rectangle
	}{
		{"as wide", image.Pt(400, 300), image.Pt(400, 300), image.Pt(400, 300), false, image.Rect(0, 0, 400, 300)},
		{"narrower", image.Pt(400, 300), image.Pt(400, 300), image.Pt(600, 300), false, image.Rect(100, 0, 500, 300)},
		{"barely narrower", image.Pt(400, 300), image.Pt(400, 300), image.Pt(420, 300), false, image.Rect(0, 0, 420, 300)},
		{"cropped at the sides", image.Pt(1000, 300), image.Pt(400, 300), image.Pt(600, 300), true, image.Rect(0, 0, 600, 300)},
		{"cropped a little", image.Pt(440, 300), image.Pt(400, 300), image.Pt(600, 300), true, image.Rect(80, 0, 520, 300)},
		{"cropped at the top", image.Pt(300, 900), image.Pt(400, 300), image.Pt(600, 300), true, image.Rect(100, 0, 500, 300)},
		{"cropped, barely narrower", image.Pt(300, 900), image.Pt(400, 300), image.Pt(450, 300), true, image.Rect(0, 0, 450, 300)},
	} {
		if got := tilePicture(&model.MessageMedia{Width: c.media.X, Height: c.media.Y}, c.natural, c.size, c.crop); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// The picture under the media has the colors of what it is made of, at the
// place they have when it covers the tile, whatever type the picture is of.
func TestBackdropPicture(t *testing.T) {
	// Its left half is red, its right blue, its top and bottom quarters,
	// which a wide tile leaves out, green.
	rgba := image.NewRGBA(image.Rect(10, 20, 210, 420))
	ycc := image.NewYCbCr(rgba.Rect, image.YCbCrSubsampleRatio444)
	nrgba := image.NewNRGBA(rgba.Rect)
	for y := 20; y < 420; y++ {
		for x := 10; x < 210; x++ {
			c := color.RGBA{R: 200, A: 255}
			if x >= 110 {
				c = color.RGBA{B: 200, A: 255}
			}
			if y < 120 || y >= 320 {
				c = color.RGBA{G: 200, A: 255}
			}
			rgba.SetRGBA(x, y, c)
			nrgba.Set(x, y, c)
			i := ycc.YOffset(x, y)
			ycc.Y[i], ycc.Cb[i], ycc.Cr[i] = color.RGBToYCbCr(c.R, c.G, c.B)
		}
	}
	size := image.Pt(600, 300)
	for _, im := range []image.Image{rgba, ycc, nrgba} {
		out := backdropPicture(im, backdropGrid(size))
		b := out.Bounds()
		left, right := out.RGBAAt(1, b.Dy()/2), out.RGBAAt(b.Dx()-2, b.Dy()/2)
		if !near(left, color.NRGBA{R: 200}) || !near(right, color.NRGBA{B: 200}) {
			t.Errorf("%T: %v at the left, %v at the right", im, left, right)
		}
		if g := out.RGBAAt(b.Dx()/2, 0).G; g > 8 {
			t.Errorf("%T: what the tile leaves out shows, %d", im, g)
		}
	}
}

// A picture whose sides are each of one color, but for the noise of its
// compression and a line or two, goes on in them; one of other sides does not.
func TestSideColors(t *testing.T) {
	frame := func(edit func(x, y int) color.RGBA) image.Image {
		im := image.NewRGBA(image.Rect(5, 5, 305, 505))
		for y := range 500 {
			for x := range 300 {
				im.SetRGBA(5+x, 5+y, edit(x, y))
			}
		}
		return im
	}
	// A picture in a frame of c.
	in := func(c color.RGBA) func(x, y int) color.RGBA {
		return func(x, y int) color.RGBA {
			if x > 20 && x < 280 && y > 20 && y < 400 {
				return color.RGBA{uint8(x), uint8(y), 90, 255}
			}
			return c
		}
	}
	black, white := color.RGBA{A: 255}, color.RGBA{255, 255, 255, 255}
	for _, c := range []struct {
		name        string
		im          image.Image
		seen        int
		across      bool
		first, last color.NRGBA
		plain       bool
	}{
		{"a black frame", frame(in(black)), 500, false, color.NRGBA{}, color.NRGBA{}, true},
		{"its top and bottom", frame(in(black)), 300, true, color.NRGBA{}, color.NRGBA{}, true},
		{"noise", frame(func(x, y int) color.RGBA {
			v := uint8(20 + (x*7+y*13)%9)
			return color.RGBA{v, v, v, 255}
		}), 500, false, color.NRGBA{R: 24, G: 24, B: 24}, color.NRGBA{R: 24, G: 24, B: 24}, true},
		{"a screenshot with lines across", frame(func(x, y int) color.RGBA {
			if y%200 == 100 {
				return color.RGBA{180, 180, 180, 255}
			}
			return in(white)(x, y)
		}), 500, false, color.NRGBA{R: 255, G: 255, B: 255}, color.NRGBA{R: 255, G: 255, B: 255}, true},
		{"each side of its own", frame(func(x, y int) color.RGBA {
			if x < 150 {
				return white
			}
			return black
		}), 500, false, color.NRGBA{R: 255, G: 255, B: 255}, color.NRGBA{}, true},
		{"a header of another color", frame(func(x, y int) color.RGBA {
			if y < 60 {
				return color.RGBA{B: 200, A: 255}
			}
			return white
		}), 500, false, color.NRGBA{}, color.NRGBA{}, false},
		{"that header cut off", frame(func(x, y int) color.RGBA {
			if y < 60 {
				return color.RGBA{B: 200, A: 255}
			}
			return white
		}), 300, false, color.NRGBA{R: 255, G: 255, B: 255}, color.NRGBA{R: 255, G: 255, B: 255}, true},
		{"a gradient", frame(func(x, y int) color.RGBA { return color.RGBA{uint8(y / 4), 0, 0, 255} }), 500, false, color.NRGBA{}, color.NRGBA{}, false},
		{"one side only", frame(func(x, y int) color.RGBA {
			if x < 150 {
				return black
			}
			return color.RGBA{uint8(y), 0, 0, 255}
		}), 500, false, color.NRGBA{}, color.NRGBA{}, false},
	} {
		first, last, plain := sideColors(c.im, c.seen, c.across)
		if plain != c.plain {
			t.Errorf("%s: plain %t", c.name, plain)
			continue
		}
		if plain && (!near(color.RGBA(first), c.first) || !near(color.RGBA(last), c.last)) {
			t.Errorf("%s: %v and %v, want %v and %v", c.name, first, last, c.first, c.last)
		}
	}
}

// A GIF that had a frame with sides of many colors is blurred beside one of a
// single color too (messageRow.blurSides): it does not change by turns.
func TestBackdropIsBlurredWhereTold(t *testing.T) {
	gtx := layout.Context{Ops: new(op.Ops)}
	var images imageOps
	plain := image.NewRGBA(image.Rect(0, 0, 100, 200))
	for i := range plain.Pix {
		plain.Pix[i] = 255
	}
	size, at := image.Pt(400, 200), image.Rect(150, 0, 250, 200)
	if images.drawBackdrop(gtx, plain, size, at, false) {
		t.Fatal("a picture of one color is blurred")
	}
	if !images.drawBackdrop(gtx, plain, size, at, true) {
		t.Fatal("a GIF that was blurred no longer is")
	}
}

// What a frame of a GIF costs: the cost must not grow with the frame.
func BenchmarkBackdropPicture(b *testing.B) {
	grid := backdropGrid(image.Pt(640, 430))
	for name, im := range map[string]image.Image{
		"rgba 480":  image.NewRGBA(image.Rect(0, 0, 320, 480)),
		"rgba 1280": image.NewRGBA(image.Rect(0, 0, 720, 1280)),
		"ycc 1280":  image.NewYCbCr(image.Rect(0, 0, 720, 1280), image.YCbCrSubsampleRatio420),
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				backdropPicture(im, grid)
			}
		})
	}
	sides := image.NewYCbCr(image.Rect(0, 0, 720, 1280), image.YCbCrSubsampleRatio420)
	b.Run("sides", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			sideColors(sides, 1280, false)
		}
	})
	// The spoiler's blur, which reads each pixel, to compare with.
	im := image.NewRGBA(image.Rect(0, 0, 720, 1280))
	b.Run("whole 1280", func(b *testing.B) {
		for b.Loop() {
			blurredPicture(im)
		}
	})
}
