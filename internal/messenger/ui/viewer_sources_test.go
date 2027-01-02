// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"slices"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// viewerPlaces are the places of the client a picture opens in the viewer
// from: each opens its place in the window, and returns what tells whether
// the pointer is over a picture there.
var viewerPlaces = []struct {
	name string
	open func(t *testing.T, h *columnHarness) (over func() bool)
	// middle is set where the middle button opens it: the other plays it.
	middle bool
}{
	{"section-photos", sectionPlace(model.SharedPhotos), false},
	{"section-videos", sectionPlace(model.SharedVideos), false},
	{"section-stories", sectionPlace(model.SharedStoryArchive), false},
	{"chat-photo", chatPlace("photo"), false},
	{"chat-story", chatPlace("story"), false},
	{"chat-round", chatPlace("round"), true},
	{"news", func(t *testing.T, h *columnHarness) func() bool {
		h.a.section = section{kind: sectionNews}
		return func() bool {
			for _, post := range h.a.news.currentList().posts {
				for _, m := range post.messages {
					if member := post.members[m.Key.MessageID]; m.Kind == model.MessagePhoto && member != nil && member.row.media.Hovered() {
						return true
					}
				}
			}
			return false
		}
	}, false},
	{"bot-gallery", inlinePlace("@gallery_bot "), false},
	{"bot-links", inlinePlace("@demo_bot links"), false},
	{"files", func(t *testing.T, h *columnHarness) func() bool {
		h.a.open(chatPick{ID: 5})
		h.frames(10)
		c := h.a.history.composer
		c.files.addPaths(c, boxPaths(t, "photo", "photo"), false)
		waitFor(t, "the files", h.frame, func() bool {
			files := c.files.files
			return len(files) == 2 && files[0].thumb != nil && files[1].thumb != nil
		})
		return func() bool { return c.files.files[0].open.Hovered() }
	}, false},
}

func chatPlace(landmark string) func(*testing.T, *columnHarness) func() bool {
	return func(t *testing.T, h *columnHarness) func() bool {
		key, ok := h.a.store.(*mockstore.Store).Landmark(landmark)
		if !ok {
			t.Fatalf("the demo has no %s", landmark)
		}
		h.a.OpenMessage(key.ChatID, key.MessageID)
		return func() bool {
			if landmark == "round" {
				// A circle tells no hover: it is found by its name.
				for _, n := range semanticsOf(&h.router).labeled("Видеосообщение") {
					if d := n.Desc.Bounds; d.Dx() > 100 && h.at.Round().In(d.Inset(d.Dx()/4)) {
						return true
					}
				}
				return false
			}
			r := h.a.history.rows[key.MessageID]
			return r != nil && r.media.Hovered()
		}
	}
}

func sectionPlace(kind model.SharedKind) func(*testing.T, *columnHarness) func() bool {
	return func(t *testing.T, h *columnHarness) func() bool {
		chat, _ := chatByID(h.a.store.Chats(), mockstore.LandmarkChat)
		if kind == model.SharedStoryArchive {
			chat = model.Chat{ID: h.a.store.Me().ID, Kind: model.KindSaved, Title: "Вы"}
		}
		p := h.a.info
		p.Open(chat)
		h.frames(5)
		p.selectSection(kind)
		waitFor(t, "the section", h.frame, func() bool { return len(p.messages) > 0 })
		return func() bool {
			for _, r := range p.renderer.rows {
				if r.media.Hovered() {
					return true
				}
			}
			return false
		}
	}
}

func inlinePlace(query string) func(*testing.T, *columnHarness) func() bool {
	return func(t *testing.T, h *columnHarness) func() bool {
		h.a.open(chatPick{ID: 5})
		h.frames(10)
		c := h.a.history.composer
		c.draft(5).editor.SetText(query)
		h.frame()
		b := &c.inline
		waitFor(t, "the results", h.frame, func() bool {
			return b.bot.ID != 0 && b.pending == nil && b.due.IsZero() && len(b.rows) > 0
		})
		return func() bool {
			for _, r := range b.rows {
				if r.shown != nil && (b.gallery && r.mediaResult() && r.button.click.Hovered() || r.preview != nil && r.preview.click.Hovered()) {
					return true
				}
			}
			return false
		}
	}
}

func buttonOf(middle bool) pointer.Buttons {
	if middle {
		return pointer.ButtonTertiary
	}
	return pointer.ButtonPrimary
}

// pictureAt is a point of the window over a picture, once it is there.
func (h *columnHarness) pictureAt(t *testing.T, over func() bool) (at f32.Point) {
	t.Helper()
	h.frames(40)
	waitFor(t, "a picture", h.frame, func() bool {
		for y := float32(70); y < float32(h.size.Y); y += 36 {
			for x := float32(240); x < float32(h.size.X); x += 36 {
				at = f32.Pt(x, y)
				h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at})
				h.at = at
				h.frame()
				if over() {
					return true
				}
			}
		}
		return false
	})
	// Until it is decoded: the viewer takes it along.
	h.frames(40)
	return at
}

// Wherever a picture opens in the viewer from, it goes there from its place,
// under the pointer.
func TestPicturesOpenFromTheirPlace(t *testing.T) {
	skipFrames(t)
	for _, place := range viewerPlaces {
		t.Run(place.name, func(t *testing.T) {
			h := newColumnHarness(t, image.Pt(1100, 760))
			h.animated = true
			at := h.pictureAt(t, place.open(t, h))
			h.mouse(at, buttonOf(place.middle))
			v := h.a.viewer
			if h.a.boxViewer != nil {
				v = h.a.boxViewer
			}
			if !v.open || v.opening.source == nil || v.opening.tile.picture == nil {
				t.Fatalf("click at %v: open %t, from a tile %t", at, v.open, v.opening.source != nil)
			}
			tile := v.opening.tile
			// A click beside a picture narrower than its bubble, on what
			// lies blurred there, opens it from its own place.
			beside := 0
			if r := h.a.history.rows[v.current]; r != nil {
				beside = max(0, (r.fill-tile.shape.Rect.Dx()+1)/2)
			}
			if over := image.Rect(tile.visible.Min.X-beside, tile.visible.Min.Y, tile.visible.Max.X+beside, tile.visible.Max.Y); !at.Round().In(over) || !tile.visible.In(tile.shape.Rect) {
				t.Fatalf("it opens from %v, seen in %v, and was clicked at %v", tile.shape.Rect, tile.visible, at)
			}
			h.frames(60)
			if !v.open || !v.opening.start.IsZero() {
				t.Fatal("the opening did not end")
			}
		})
	}
}

// TestRenderViewerPlaces saves the way of a picture into the viewer from each
// place, a sheet of frames for each.
//
//	VIEWER_PLACES_PNG_DIR=/tmp/places go test ./internal/messenger/ui -run RenderViewerPlaces
func TestRenderViewerPlaces(t *testing.T) { rendering(t, viewerPlacesRender) }

func viewerPlacesRender(t *testing.T) {
	dir := os.Getenv("VIEWER_PLACES_PNG_DIR")
	if dir == "" {
		t.Skip("set VIEWER_PLACES_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, place := range viewerPlaces {
		h := newColumnHarness(t, image.Pt(1100, 760))
		h.animated = true
		at := h.pictureAt(t, place.open(t, h))
		f := &filmstrip{h: h, dir: dir, scale: .4, cols: 4}
		f.take()
		h.mouse(at, buttonOf(place.middle))
		if h.a.viewer.opening.source == nil && h.a.boxViewer == nil {
			t.Errorf("%s: opened %t, from no place", place.name, h.a.viewer.open)
		}
		f.film(6, 4)
		h.frames(40)
		f.take()
		f.save("open-" + place.name)
	}
}

// The window of an article has a viewer of its own, which its photos open in
// from their places too.
func TestArticlePhotoOpensFromItsPlace(t *testing.T) {
	skipFrames(t)
	store := mockstore.New(time.Now(), 0)
	key, _ := store.Landmark("article")
	i := slices.IndexFunc(store.History(key.ChatID).Messages, func(m model.Message) bool { return m.Key == key })
	view := newArticleView(store, localization.For("ru"), store.History(key.ChatID).Messages[i], "", func() {})
	t.Cleanup(view.Close)
	var router input.Router
	now := time.Unix(1_790_000_000, 0)
	frame := func() {
		settleBubble()
		gtx := layout.Context{Ops: new(op.Ops), Source: router.Source(), Now: now, Constraints: layout.Exact(image.Pt(700, 600)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
		view.images.BeginFrame()
		view.page.media.BeginFrame()
		view.layout(gtx, true)
		view.page.media.EndFrame()
		view.images.EndFrame()
		router.Frame(gtx.Ops)
		now = now.Add(time.Second / 60)
	}
	send := func(kind pointer.Kind, at f32.Point, button pointer.Buttons) {
		router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: button, Position: at, Time: time.Duration(now.UnixNano())})
		frame()
	}
	var at f32.Point
	// The viewer opens from the picture, which a goroutine reads.
	over := func() bool {
		for y := float32(20); y < 600; y += 30 {
			at = f32.Pt(350, y)
			send(pointer.Move, at, 0)
			if r := view.page.rows[key.MessageID]; r != nil {
				for _, media := range r.articleState.media {
					if media.media.Hovered() {
						im, _ := view.page.media.Frame(media.tile, false)
						return im != nil
					}
				}
			}
		}
		view.list.Position.BeforeEnd = true
		view.list.Position.Offset += 200
		return false
	}
	waitFor(t, "a photo of the article", frame, over)
	// What else of the article comes moves the photo: it is clicked where it
	// is once all is there.
	waitFormulas(t)
	for range 40 {
		frame()
	}
	waitFor(t, "the photo in its place", frame, over)
	send(pointer.Press, at, pointer.ButtonPrimary)
	send(pointer.Release, at, 0)
	v := view.viewer
	if !v.open || v.opening.source == nil || !at.Round().In(v.opening.tile.visible) {
		t.Fatalf("click at %v: open %t, from a tile %t, seen in %v", at, v.open, v.opening.source != nil, v.opening.tile.visible)
	}
}
