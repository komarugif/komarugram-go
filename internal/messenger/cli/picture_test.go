// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/terminal"
)

// blocks counts the cells of a screen that pictures are drawn with.
func blocks(screen string) int {
	n := 0
	for _, r := range screen {
		// But for the mark of what is chosen, and what spoilers are filled with.
		if r >= '▁' && r <= '▟' && r != '▌' && r != spoilerMark {
			n++
		}
	}
	return n
}

// photoStore has photos of the demo as a chat's history, of which the last
// few are loaded, and tells how each was asked for.
type photoStore struct {
	*mockstore.Store
	messages []model.Message
	loaded   int
	err      error
	// mu guards automatic: two pictures are drawn at once.
	mu        sync.Mutex
	automatic []bool
}

func newPhotoStore(t *testing.T, n, loaded int) *photoStore {
	s := &photoStore{Store: mockstore.New(testNow, 0), loaded: loaded}
	for _, m := range s.Store.History(5).Messages {
		if m.Kind == model.MessagePhoto && m.GroupedID == 0 && !m.MediaSpoiler && len(s.messages) < n {
			m.Key.MessageID, m.Text, m.Entities, m.Date = model.MessageID(len(s.messages)+1), "снимок "+string(rune('A'+len(s.messages))), nil, testNow
			s.messages = append(s.messages, m)
		}
	}
	if len(s.messages) < n {
		t.Fatalf("the demo has %d photos", len(s.messages))
	}
	return s
}

func (s *photoStore) History(int64) model.History {
	return model.History{Messages: s.messages[len(s.messages)-s.loaded:]}
}

func (s *photoStore) FolderDialogs() []model.Chat { return withoutEmoji(s.Store) }

func (s *photoStore) Media(ctx context.Context, m model.Message) ([]byte, error) {
	s.mu.Lock()
	s.automatic = append(s.automatic, model.IsAutomatic(ctx))
	s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	return s.Store.Media(ctx, m)
}

func (s *photoStore) ChatPhotos(_ context.Context, _ int64, anchor model.MessageID, dir, limit int) (page model.GalleryPage, err error) {
	for _, m := range s.messages {
		if dir < 0 && m.Key.MessageID < anchor || dir > 0 && m.Key.MessageID > anchor {
			page.Messages = append(page.Messages, m)
		}
	}
	return page, nil
}

// A picture opens over the chat, in place of nothing but what is under it,
// and gives the chat back at the picture shown last.
func TestPictureOpensOverTheChat(t *testing.T) {
	windows := 0
	h := newHarness(t, newPhotoStore(t, 3, 2), func(o *Options) {
		o.View = func(Store, model.Message, []model.Message) error { windows++; return nil }
	})
	chat := h.open("Мама")
	if blocks(chat) != 0 {
		t.Fatalf("the history has pictures by default:\n%s", chat)
	}
	h.want(h.press(ctrlO), "Загрузка", "Esc закрыть")
	h.settle()
	screen := h.draw()
	h.want(screen, "снимок C", "15:00", "Позвони, как освободишься", "> Сообщение")
	if blocks(screen) < 200 {
		t.Errorf("no picture:\n%s", screen)
	}
	// Letters are not written to the chat behind it.
	h.want(h.press("ф"), "> Сообщение")
	// The one before is loaded, the first is asked of the store.
	h.press(left)
	h.settle()
	h.want(h.draw(), "снимок B")
	h.press(left)
	h.settle() // The page,
	h.draw()
	h.settle() // and its picture.
	h.want(h.draw(), "снимок A")
	h.want(h.press(left), "Дальше фото и видео нет")
	h.press(right, right)
	h.want(h.draw(), "снимок C")
	h.press(ctrlO)
	if windows != 1 || h.a.shown == nil {
		t.Errorf("%d windows opened, the picture is open: %v", windows, h.a.shown != nil)
	}
	screen = h.press(left, escape)
	if blocks(screen) != 0 || h.a.chat.selected != 2 {
		t.Errorf("closed at message %d:\n%s", h.a.chat.selected, screen)
	}
	h.want(h.press(escape, "текст"), "> текст")
	for range 2 {
		h.press(ctrlO)
		if _, _, cursor := h.screen.GetCursor(); cursor {
			t.Error("the field has its cursor under the picture")
		}
		h.press(escape)
	}
}

// Without a display a picture, and the still of a video, open over the chat
// whatever the settings say.
func TestPictureWithoutADisplay(t *testing.T) {
	store := newPhotoStore(t, 1, 1)
	video := store.messages[0]
	video.Kind, video.Text = model.MessageVideo, ""
	video.Media = &model.MessageMedia{ID: "video", Thumbnail: video.Media, Width: 640, Height: 360}
	store.messages[0] = video
	h := newHarness(t, store, func(o *Options) {
		o.Preferences.SetTerminal(preferences.Terminal{PicturesInWindow: true})
		o.Viewable = func(model.Message) bool { return true }
		o.View = func(Store, model.Message, []model.Message) error { return ErrNoDisplay }
	})
	h.open("Мама")
	h.press(ctrlO)
	h.settle()
	screen := h.draw()
	h.want(screen, "[Видео]")
	if blocks(screen) < 200 {
		t.Errorf("no still:\n%s", screen)
	}
	h.want(h.press(ctrlO), "Нет графического окружения")
}

func TestPictureThatDoesNotLoad(t *testing.T) {
	store := newPhotoStore(t, 1, 1)
	store.err = errors.New("FILE_REFERENCE_EXPIRED")
	h := newHarness(t, store, nil)
	h.open("Мама")
	h.press(ctrlO)
	h.settle()
	h.want(h.draw(), "FILE_REFERENCE_EXPIRED", "Ctrl+R")
	store.err = nil
	h.press(ctrlR)
	h.settle()
	if screen := h.draw(); blocks(screen) < 200 {
		t.Errorf("not loaded again:\n%s", screen)
	}
}

// Asked for in the settings, pictures are among the messages: as the rules of
// automatic downloads allow, and not from under a spoiler.
func TestPicturesInHistory(t *testing.T) {
	store := newPhotoStore(t, 1, 1)
	h := newHarness(t, store, func(o *Options) {
		o.Preferences.SetTerminal(preferences.Terminal{PicturesInHistory: true})
	})
	loading := h.open("Мама")
	h.settle()
	screen := h.draw()
	if blocks(screen) < 100 || len(store.automatic) != 1 || !store.automatic[0] {
		t.Fatalf("asked for %v:\n%s", store.automatic, screen)
	}
	// The room was there before the picture.
	if a, b := strings.Index(loading, "снимок A"), strings.Index(screen, "снимок A"); strings.Count(loading[:a], "\n") != strings.Count(screen[:b], "\n") {
		t.Errorf("the history moved as the picture came:\n%s\n%s", loading, screen)
	}

	store.messages[0].MediaSpoiler = true
	if screen := h.draw(); blocks(screen) != 0 {
		t.Errorf("a picture under a spoiler shows:\n%s", screen)
	}
	if screen := h.press(up, ctrlP); blocks(screen) < 100 {
		t.Errorf("uncovered, it does not:\n%s", screen)
	}

	// One that is not to download on its own is only named, until opened.
	store.messages[0].MediaSpoiler = false
	store.messages[0].Media = store.messages[0].WithMedia(store.messages[0].Media).Media
	other := *store.messages[0].Media
	other.ID, other.Variants = "refused", nil
	store.messages[0].Media, store.err = &other, model.ErrNotAutomatic
	h.draw()
	h.settle()
	screen = h.draw()
	h.want(screen, "[Фото]", "снимок A")
	if blocks(screen) != 0 {
		t.Errorf("a refused picture shows:\n%s", screen)
	}
}

// pixelScreen is a screen that shows pictures in pixels, as far as the client
// can tell.
type pixelScreen struct {
	*terminal.Screen
	mu    sync.Mutex
	sizes []image.Point
	cells []image.Point
	last  image.Image
	freed int
	// frames are those of the pictures that move, and steps what they were
	// told.
	frames []int
	steps  []int64
	// held are the reels told to stand still, at the frame heldAt, and sought
	// the frames they were told to show from.
	held   map[*terminal.Graphic]bool
	heldAt int
	sought []int
	// reels are how many frames each GIF was sent, and played those shown of
	// one that passes, which passing is set for; ended is how many are whole.
	reels   map[*terminal.Graphic]int
	played  int
	ended   int
	passing bool
}

func (s *pixelScreen) Graphics() bool          { return true }
func (s *pixelScreen) CellPixels() image.Point { return image.Pt(10, 20) }
func (s *pixelScreen) Free(*terminal.Graphic)  { s.freed++ }
func (s *pixelScreen) Upload(im image.Image, cells image.Point) (*terminal.Graphic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sizes, s.cells, s.last = append(s.sizes, im.Bounds().Size()), append(s.cells, cells), im
	return new(terminal.Graphic), nil
}

func (s *pixelScreen) UploadFrames(im image.Image, frames int, cells image.Point) (*terminal.Graphic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frames, s.last = append(s.frames, frames), im
	return new(terminal.Graphic), nil
}

func (s *pixelScreen) OpenReel(image.Point) (*terminal.Graphic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reels == nil {
		s.reels = map[*terminal.Graphic]int{}
	}
	g := new(terminal.Graphic)
	s.reels[g] = 0
	return g, nil
}

func (s *pixelScreen) AddFrame(g *terminal.Graphic, im image.Image) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reels[g]++
	s.last = im
	return nil
}

func (s *pixelScreen) EndReel(*terminal.Graphic) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended++
}

func (s *pixelScreen) PassReel(*terminal.Graphic) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.passing = true
}

func (s *pixelScreen) ReelRoom(ctx context.Context, g *terminal.Graphic, wait time.Duration) (bool, error) {
	for end := time.Now().Add(wait); ctx.Err() == nil; {
		s.mu.Lock()
		room := !s.held[g] && (!s.passing || s.reels[g] < s.played+5)
		s.mu.Unlock()
		if room {
			return true, nil
		}
		if time.Now().After(end) {
			return false, nil
		}
		time.Sleep(time.Millisecond)
	}
	return false, ctx.Err()
}

// sent is how many frames all GIFs were sent, of how many.
func (s *pixelScreen) sent() (frames, reels int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range s.reels {
		frames += n
	}
	return frames, len(s.reels)
}

func (s *pixelScreen) HoldReel(g *terminal.Graphic, held bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held == nil {
		s.held = map[*terminal.Graphic]bool{}
	}
	s.held[g] = held
	return s.heldAt
}
func (s *pixelScreen) SeekReel(_ *terminal.Graphic, at int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sought = append(s.sought, at)
}
func (s *pixelScreen) Moves() bool     { return len(s.frames) > 0 || len(s.reels) > 0 }
func (s *pixelScreen) Step(step int64) { s.steps = append(s.steps, step) }

// On a terminal that shows them pictures are sent as they are, once, and let
// go of with the account; the settings can have them drawn by characters.
func TestPicturesInPixels(t *testing.T) {
	var screen *pixelScreen
	h := newHarnessOn(t, newPhotoStore(t, 1, 1), nil, func(s *terminal.Screen) tcell.Screen {
		screen = &pixelScreen{Screen: s}
		return screen
	})
	cellOf, _ := new(terminal.Graphic).Cell(0, 0)
	pixels := func(screen string) int { return strings.Count(screen, cellOf[:len("\U0010eeee")]) }
	h.open("Мама")
	h.press(ctrlO)
	h.settle()
	shown := h.draw()
	if n := pixels(shown); n < 200 || blocks(shown) != 0 {
		t.Fatalf("%d cells of the picture, %d of blocks:\n%s", n, blocks(shown), shown)
	}
	// As many pixels as its cells have, more than characters could show.
	if len(screen.sizes) != 1 || screen.sizes[0].X < 400 || screen.sizes[0] != image.Pt(screen.cells[0].X*10, screen.cells[0].Y*20) {
		t.Errorf("sent as %v for %v cells", screen.sizes, screen.cells)
	}
	h.press(escape, ctrlO)
	if len(screen.sizes) != 1 {
		t.Errorf("sent %d times", len(screen.sizes))
	}

	h.press(escape, escape, escape)
	h.want(h.press("s", enter), "[x] Чёткие картинки")
	h.a.Preferences.SetTerminal(preferences.Terminal{PicturesInBlocks: true})
	h.press(escape, escape, enter, ctrlO)
	h.settle()
	if shown := h.draw(); pixels(shown) != 0 || blocks(shown) < 200 {
		t.Errorf("not drawn by characters:\n%s", shown)
	}
	h.a.open("2")
	h.settle()
	if screen.freed != 1 {
		t.Errorf("%d pictures let go of with the account", screen.freed)
	}
}

// smallStore has a photo smaller than the room there is for it.
type smallStore struct {
	*oneStore
	data []byte
}

func (s smallStore) Media(context.Context, model.Message) ([]byte, error) { return s.data, nil }

// The terminal never scales a picture, which Konsole does by repeating rows:
// it gets as many pixels as the cells have. A photo smaller than its room
// stays as it is, pixel for pixel; the still of a video is stretched.
func TestSmallPictureIsNotStretched(t *testing.T) {
	photo := image.NewRGBA(image.Rect(0, 0, 205, 130))
	for i := range photo.Pix {
		photo.Pix[i] = byte(i*i>>4) | byte(255*(i%4/3))
	}
	var data bytes.Buffer
	if err := png.Encode(&data, photo); err != nil {
		t.Fatal(err)
	}
	var screen *pixelScreen
	store := smallStore{&oneStore{Store: mockstore.New(testNow, 0)}, data.Bytes()}
	store.messages = []model.Message{{Key: model.MessageKey{MessageID: 1}, Date: testNow, Kind: model.MessagePhoto,
		Media: &model.MessageMedia{ID: "small", Width: 205, Height: 130}}}
	h := newHarnessOn(t, store, func(o *Options) {
		o.Viewable = func(model.Message) bool { return true }
		o.View = func(Store, model.Message, []model.Message) error { return ErrNoDisplay }
	}, func(s *terminal.Screen) tcell.Screen {
		screen = &pixelScreen{Screen: s}
		return screen
	})
	h.open("Мама")
	h.press(ctrlO)
	h.settle()
	h.draw()
	if len(screen.cells) != 1 || screen.cells[0] != image.Pt(21, 7) || screen.sizes[0] != image.Pt(210, 140) {
		t.Fatalf("sent as %v for %v cells", screen.sizes, screen.cells)
	}
	for _, at := range []image.Point{{0, 0}, {204, 129}, {77, 31}} {
		if got, want := screen.last.At(at.X+2, at.Y+5), photo.At(at.X, at.Y); got != want {
			t.Errorf("the pixel at %v is %v, was %v", at, got, want)
		}
	}

	video := store.messages[0]
	video.Kind, video.Media = model.MessageVideo, &model.MessageMedia{ID: "video", Width: 1920, Height: 1217, Thumbnail: video.Media}
	store.messages[0] = video
	h.press(escape, ctrlO)
	h.settle()
	h.draw()
	if last := len(screen.cells) - 1; last != 1 || screen.cells[last].X < 40 || screen.sizes[last] != image.Pt(screen.cells[last].X*10, screen.cells[last].Y*20) {
		t.Errorf("the still is sent as %v for %v cells", screen.sizes, screen.cells)
	}
}

// Where something is under a picture its sides are of its edge's color, and
// else transparent.
func TestPictureSides(t *testing.T) {
	photo := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for i := range photo.Pix {
		photo.Pix[i] = 200
		if i%4 == 3 {
			photo.Pix[i] = 255
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, photo); err != nil {
		t.Fatal(err)
	}
	for _, solid := range []bool{false, true} {
		im, err := inCells(context.Background(), data.Bytes(), image.Pt(50, 20), false, solid)
		if err != nil || im.Bounds().Size() != image.Pt(50, 20) {
			t.Fatal(im.Bounds(), err)
		}
		for _, x := range []int{0, 4, 45, 49} {
			if _, _, _, alpha := im.At(x, 10).RGBA(); (alpha != 0) != solid {
				t.Errorf("solid %v: alpha %d at %d", solid, alpha, x)
			}
		}
	}
}

func TestFitCells(t *testing.T) {
	for _, c := range []struct {
		w, h   int
		aspect float64
		want   image.Point
	}{
		{800, 400, 0.5, image.Pt(40, 10)},
		{400, 800, 0.5, image.Pt(20, 20)},
		{400, 400, 1, image.Pt(20, 20)},
		{10000, 1, 0.5, image.Pt(40, 1)},
		{1, 10000, 0.5, image.Pt(1, 20)},
		{0, 0, 0.5, image.Pt(40, 20)},
	} {
		if got := fitCells(c.w, c.h, image.Pt(40, 20), c.aspect); got != c.want {
			t.Errorf("%d×%d at %v: %v, want %v", c.w, c.h, c.aspect, got, c.want)
		}
	}
}

// sixelScreen is a screen in pixels by sixels.
type sixelScreen struct{ *pixelScreen }

func (sixelScreen) Graphics() bool          { return false }
func (sixelScreen) Sixel() bool             { return true }
func (sixelScreen) MostPixels() image.Point { return image.Pt(600, 1000) }

// By sixels pictures are in pixels, no larger than the terminal takes: those
// among the messages first drawn by characters, which stay under them.
func TestPictureBySixels(t *testing.T) {
	var screen *pixelScreen
	h := newHarnessOn(t, newPhotoStore(t, 1, 1), func(o *Options) {
		o.Preferences.SetTerminal(preferences.Terminal{PicturesInHistory: true})
	}, func(s *terminal.Screen) tcell.Screen {
		screen = &pixelScreen{Screen: s}
		return sixelScreen{screen}
	})
	cellOf, _ := new(terminal.Graphic).Cell(0, 0)
	pixels := func(screen string) int { return strings.Count(screen, cellOf[:len("\U0010eeee")]) }
	h.open("Мама")
	h.settle()
	first := h.draw()
	if blocks(first) < 100 || pixels(first) != 0 {
		t.Fatalf("the characters are not first:\n%s", first)
	}
	h.settle()
	if s := h.draw(); len(screen.sizes) != 1 || pixels(s) != screen.cells[0].X*screen.cells[0].Y {
		t.Fatalf("sent as %v for the history:\n%s", screen.sizes, s)
	}
	area := h.a.chat.media[0][0]
	if row := h.a.chat.rows[0][area.picture.Y]; row.width()-area.picture.X != screen.cells[0].X {
		t.Errorf("%d cells of %v", row.width()-area.picture.X, screen.cells[0])
	}
	h.press(ctrlO)
	h.settle()
	if s := h.draw(); pixels(s) < 100 || len(screen.sizes) != 2 || screen.sizes[1].X != 600 {
		t.Fatalf("sent as %v:\n%s", screen.sizes, s)
	}
	h.press(escape, escape, escape)
	h.want(h.press("s", enter), "[x] Чёткие картинки (протокол Sixel)")
	h.a.Preferences.SetTerminal(preferences.Terminal{PicturesInBlocks: true})
	h.press(escape, escape, enter, ctrlO)
	h.settle()
	if s := h.draw(); pixels(s) != 0 || blocks(s) < 100 {
		t.Errorf("not drawn by characters:\n%s", s)
	}
}
