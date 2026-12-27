// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// blocks counts the cells of a screen that pictures are drawn with.
func blocks(screen string) int {
	n := 0
	for _, r := range screen {
		// But for the mark of what is chosen.
		if r >= '▁' && r <= '▟' && r != '▌' {
			n++
		}
	}
	return n
}

// photoStore has photos of the demo as a chat's history, of which the last
// few are loaded, and tells how each was asked for.
type photoStore struct {
	*mockstore.Store
	messages  []model.Message
	loaded    int
	automatic []bool
	err       error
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

func (s *photoStore) Media(ctx context.Context, m model.Message) ([]byte, error) {
	s.automatic = append(s.automatic, model.IsAutomatic(ctx))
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
