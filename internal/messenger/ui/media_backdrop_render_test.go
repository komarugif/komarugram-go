// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/layout"
)

// sceneStore is a menuStore whose media are a scene painted at their size:
// balloons over a field at dusk, another for each media.
type sceneStore struct{ *menuStore }

// sceneFrames are the colors of the frames some scenes are in.
var sceneFrames = map[int]color.RGBA{
	sceneSeed("photo/black"): {A: 255}, sceneSeed("photo/white"): {250, 250, 250, 255}, sceneSeed("gif/black"): {A: 255},
}

func sceneSeed(id string) (seed int) {
	for _, c := range id {
		seed = seed*7 + int(c)
	}
	return seed
}

func (s *sceneStore) Media(_ context.Context, m model.Message) ([]byte, error) {
	size := image.Pt(m.Media.Width, m.Media.Height)
	seed := sceneSeed(m.Media.ID)
	var b bytes.Buffer
	if m.Media.MIMEType != "image/gif" {
		err := jpeg.Encode(&b, sceneOf(size, seed, 0), nil)
		return b.Bytes(), err
	}
	g := &gif.GIF{}
	for n := range 4 {
		im := image.NewPaletted(image.Rectangle{Max: size}, palette.WebSafe)
		draw.Draw(im, im.Rect, sceneOf(size, seed, n), image.Point{}, draw.Src)
		g.Image, g.Delay = append(g.Image, im), append(g.Delay, 20)
	}
	err := gif.EncodeAll(&b, g)
	return b.Bytes(), err
}

func sceneOf(size image.Point, seed, step int) *image.RGBA {
	im := image.NewRGBA(image.Rectangle{Max: size})
	if frame, ok := sceneFrames[seed]; ok {
		// In a frame with room for a caption, as a demotivator.
		draw.Draw(im, im.Rect, image.NewUniform(frame), image.Point{}, draw.Src)
		inner := image.Rect(size.X/12, size.Y/20, size.X-size.X/12, size.Y*4/5)
		draw.Draw(im, inner, sceneOf(inner.Size(), seed+1, step), image.Point{}, draw.Src)
		return im
	}
	w, h := float64(size.X), float64(size.Y)
	unit := math.Min(w, h)
	balloons := []color.RGBA{{230, 80, 60, 255}, {250, 190, 60, 255}, {70, 150, 220, 255}, {240, 240, 235, 255}}
	for y := range size.Y {
		v := float64(y) / h
		sky := color.RGBA{uint8(60 + 170*v), uint8(80 + 70*v), uint8(140 - 20*v), 255}
		for x := range size.X {
			c := sky
			if v > .78+.03*math.Sin(float64(x)/w*6+float64(seed)) {
				c = color.RGBA{uint8(40 + 30*v), uint8(90 - 20*v), 50, 255}
			}
			for i, b := range balloons {
				bx := w * math.Mod(.17+.27*float64(i+seed%5)+.05*float64(step), 1)
				by := h * (.25 + .12*float64((i+seed)%4))
				if math.Hypot(float64(x)-bx, float64(y)-by) < unit*(.09+.02*float64(i)) {
					c = b
				}
			}
			im.SetRGBA(x, y, c)
		}
	}
	return im
}

// TestRenderMediaBackdrop saves bubbles wider than their media, for looking
// at what lies beside those: MEDIA_BACKDROP_PNG_DIR=/tmp/backdrop.
func TestRenderMediaBackdrop(t *testing.T) { rendering(t, mediaBackdropRender) }

func mediaBackdropRender(t *testing.T) {
	dir := os.Getenv("MEDIA_BACKDROP_PNG_DIR")
	if dir == "" {
		t.Skip("set MEDIA_BACKDROP_PNG_DIR to a directory")
	}
	long := strings.Repeat("Подпись длиннее, чем вложение над ней: пузырь становится шире картинки. ", 9)
	media := func(id, mime string, w, h int) *model.MessageMedia {
		return &model.MessageMedia{ID: id, MIMEType: mime, Width: w, Height: h}
	}
	photo := func(id string, w, h int) *model.MessageMedia { return media("photo/"+id, "image/jpeg", w, h) }
	album := func(m *model.Message, sizes ...image.Point) {
		m.Kind = model.MessagePhoto
		for j, s := range sizes {
			id := string(rune('a' + j))
			m.Attachments = append(m.Attachments, model.Message{Key: model.MessageKey{ChatID: 1, MessageID: m.Key.MessageID*100 + model.MessageID(j)}, Kind: model.MessagePhoto, Media: photo("album"+id, s.X, s.Y), ContentRevision: 1})
		}
		m.Attachments[0].Text, m.Text = long, ""
	}
	scenes := map[string]func(m []model.Message){
		"photos": func(m []model.Message) {
			m[0].Kind, m[0].Media, m[0].Text = model.MessagePhoto, photo("tall", 720, 1280), long
			m[1].Kind, m[1].Media, m[1].Text = model.MessagePhoto, photo("wide", 1280, 720), long
			m[1].Outgoing = true
			// The time stays on the picture's tile.
			m[2].Kind, m[2].Media, m[2].Text = model.MessagePhoto, photo("reply", 500, 1400), ""
			m[2].ReplyToMessageID = 2
			m[3].Kind, m[3].Media, m[3].Text = model.MessagePhoto, photo("buttons", 500, 1100), ""
			m[3].Buttons = [][]model.MessageButton{{{Kind: "url", Text: "Открыть страницу с условиями доставки", URL: "https://example.com"}}}
		},
		"moving": func(m []model.Message) {
			m[0].Kind, m[0].Media, m[0].Text = model.MessageGIF, media("gif/1", "image/gif", 240, 320), long
			m[1].Kind, m[1].Text = model.MessageVideo, long
			m[1].Media = media("video/1", "video/mp4", 720, 1280)
			m[1].Media.Duration, m[1].Media.Thumbnail = 83e9, photo("poster", 180, 320)
			m[2].Kind, m[2].Media, m[2].Text, m[2].MediaSpoiler = model.MessagePhoto, photo("spoiler", 720, 1280), long, true
			m[3].Text = "https://example.com"
			m[3].WebPage = &model.WebPreview{URL: "https://example.com", Site: "Example", Title: "Видео на странице",
				Description: strings.Repeat("Описание страницы, которое шире её видео. ", 5), VideoKind: model.MessageVideo, Video: m[1].Media}
		},
		"framed": func(m []model.Message) {
			m[0].Kind, m[0].Media, m[0].Text = model.MessageGIF, media("gif/black", "image/gif", 240, 320), long
			m[1].Kind, m[1].Media, m[1].Text = model.MessagePhoto, photo("white", 720, 1280), long
			m[1].Outgoing = true
			album(&m[2], image.Pt(720, 1000), image.Pt(700, 1000))
			m[2].Attachments[0].Media = photo("black", 720, 1000)
		},
		"albums": func(m []model.Message) {
			album(&m[0], image.Pt(1280, 720), image.Pt(720, 1280), image.Pt(1000, 1000))
			album(&m[1], image.Pt(720, 1600), image.Pt(700, 1500))
			m[1].Outgoing = true
			album(&m[2], image.Pt(2400, 800), image.Pt(2400, 900))
		},
	}
	l := localization.For("ru")
	for name, scene := range scenes {
		for _, v := range []struct {
			name  string
			dark  bool
			width int
		}{{"", false, 800}, {"-dark", true, 800}, {"-phone", false, 400}, {"-wide", false, 1100}} {
			if v.dark && name != "photos" || v.name == "-wide" && name != "albums" && name != "framed" {
				continue
			}
			h := newMenuHarnessOn(t, func(_ *menuStore, m []model.Message) {
				for i := range m {
					m[i].SenderID, m[i].SenderName = int64(i+1), "Анна"
				}
				scene(m)
			}, func(s *menuStore) model.ConversationStore { return &sceneStore{s} })
			p := h.page
			colors := schemes.SchemeBaselineLight()
			if v.dark {
				colors = schemes.SchemeBaselineDark()
			}
			renderFrames(t, image.Pt(v.width, 3600), filepath.Join(dir, "backdrop-"+name+v.name+".png"), func(gtx layout.Context) {
				wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, colors))
				p.images.BeginFrame()
				p.media.BeginFrame()
				p.Layout(gtx, model.Chat{ID: 1, Title: "Чат", Kind: model.KindGroup}, l, false)
				p.list.Position.First, p.list.Position.Offset, p.list.Position.BeforeEnd = 0, 0, true
				p.media.EndFrame()
				p.images.EndFrame()
			})
		}
	}
}
