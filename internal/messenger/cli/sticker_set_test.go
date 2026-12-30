// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/terminal"
)

// setStore has a chat of one sticker, the fourth of a set of so many.
type setStore struct {
	fileStore
	items int
	// kept is whether the set is there before Telegram gives it, and err what
	// Telegram says in place of that.
	kept  bool
	err   error
	asked atomic.Int32
	ref   model.StickerSetRef
}

func (s *setStore) set() model.StickerSet {
	set := model.StickerSet{Title: "Коты", Count: s.items}
	for i := range s.items {
		id := fmt.Sprintf("sticker/%d", i)
		set.Items = append(set.Items, model.PickerItem{ID: id, Emoji: "🐈", Media: model.Message{Kind: model.MessageSticker,
			Media: &model.MessageMedia{ID: id, MIMEType: "application/x-tgsticker", Width: 512, Height: 512}}})
	}
	return set
}

func (s *setStore) StickerSet(_ context.Context, ref model.StickerSetRef) (model.StickerSet, error) {
	s.asked.Add(1)
	s.ref = ref
	return s.set(), s.err
}

func (s *setStore) SetStickerSetInstalled(context.Context, model.StickerSetRef, bool) error {
	return errors.New("not to be called")
}

func (s *setStore) CachedStickerSet(context.Context, model.StickerSetRef) (model.StickerSet, bool) {
	return s.set(), s.kept
}

func newSetHarness(t *testing.T, items int, on func(*pixelScreen) tcell.Screen) (*harness, *setStore, *pixelScreen) {
	data, err := os.ReadFile("../../../assets/stickers/sample.tgs")
	if err != nil {
		t.Fatal(err)
	}
	store := &setStore{items: items, fileStore: fileStore{&oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "sticker/3", MIMEType: "application/x-tgsticker",
			Width: 512, Height: 512, StickerSet: &model.StickerSetRef{Type: "id", ID: 7}}}}}, data}}
	screen := new(pixelScreen)
	h := newHarnessOn(t, store, nil, func(s *terminal.Screen) tcell.Screen {
		screen.Screen = s
		return on(screen)
	})
	h.a.film = func(s filmSource) (openFilm, func(), error) {
		return func(_ context.Context, at time.Duration) (film, error) {
			return &testFilm{frames: 20, at: int(at / motionStep)}, nil
		}, func() {}, nil
	}
	h.open("Мама")
	return h, store, screen
}

// moving is the sticker numbered i of the set as it plays, nil for one that has
// not.
func (h *harness) moving(i int) *picture {
	for key, one := range h.a.pictures.kept {
		if one.reel != nil && key.media == fmt.Sprintf("set/sticker/%d/moving", i) {
			return one
		}
	}
	return nil
}

func (h *harness) waitWhole(i int) *picture {
	h.t.Helper()
	h.wait(fmt.Sprintf("sticker %d does not play", i), func() bool { one := h.moving(i); return one != nil && one.reel.whole && one.rows != nil })
	return h.moving(i)
}

// Enter on a sticker opens its set at it. It plays alone: the one before stands
// still at its frame, goes on when it is chosen again with nothing sent anew,
// and shows from that frame though the terminal had to forget it.
func TestStickerSetPlaysTheChosen(t *testing.T) {
	h, store, screen := newSetHarness(t, 40, onItself)
	h.a.Preferences.SetTerminal(inHistory)
	h.draw()
	h.wait("the chat's does not play", func() bool { one := h.reelOf(); return one != nil && one.reel.whole })
	inChat := h.reelOf()
	h.want(h.press(up), "Enter набор стикеров")
	h.press(enter)
	first := h.waitWhole(3)
	h.want(h.draw(), "Коты · 40 стикеров", "4/40", "Esc закрыть")
	if store.ref.ID != 7 {
		t.Errorf("asked for %+v", store.ref)
	}
	if _, reels := screen.sent(); reels != 2 || !inChat.reel.held || first.reel.held {
		t.Errorf("%d reels, the chat's held %v, the chosen %v", reels, inChat.reel.held, first.reel.held)
	}
	if n := len(h.a.pictures.kept); n > setColumns*setRows+4 {
		t.Errorf("%d pictures for one screen of the set", n)
	}

	screen.heldAt = 6
	h.press(right)
	second := h.waitWhole(4)
	if !first.reel.held || second.reel.held || h.a.stopped["sticker/3"] != 6 {
		t.Errorf("the first held %v, the second %v, stopped %v", first.reel.held, second.reel.held, h.a.stopped)
	}
	if first.used <= h.a.pictures.frame {
		t.Error("the one that stands still is not shown")
	}
	frames, _ := screen.sent()
	h.press(left)
	if n, _ := screen.sent(); n != frames || first.reel.held || !second.reel.held || h.moving(3) != first {
		t.Errorf("chosen again: %d frames of %d, held %v", n, frames, first.reel.held)
	}

	// Forgotten, it stands and starts at the same frame.
	h.press(right)
	for key, one := range h.a.pictures.kept {
		if one == first {
			h.a.pictures.drop(key)
		}
	}
	h.draw()
	still := false
	for key := range h.a.pictures.kept {
		still = still || key.media == "set/sticker/3" && key.step == 6
	}
	if !still || h.moving(3) != nil {
		t.Error("it does not stand at its frame")
	}
	screen.sought = nil
	h.press(left)
	h.waitWhole(3)
	if len(screen.sought) != 1 || screen.sought[0] != 6 {
		t.Errorf("shown from %v", screen.sought)
	}

	h.press(escape)
	if h.a.set != nil || inChat.reel.held || !h.moving(3).reel.held {
		t.Error("closed, the chat does not play on")
	}
}

// The keys and the mouse go about the set and stay in it.
func TestStickerSetMoves(t *testing.T) {
	h, _, _ := newSetHarness(t, 38, func(s *pixelScreen) tcell.Screen { return s })
	h.press(up, enter)
	h.wait("no set", func() bool { return h.a.set.fresh })
	h.draw()
	at := func(want int, keys ...string) {
		t.Helper()
		h.press(keys...)
		if h.a.set.at != want {
			t.Fatalf("%v chose %d, not %d", keys, h.a.set.at, want)
		}
	}
	columns := h.a.stickerSet.columns
	if columns < 3 {
		t.Fatalf("%d columns", columns)
	}
	h.a.set.at = 1
	at(0, left)
	at(0, left)
	at(1, right)
	at(1, up)
	at(1+columns, down)
	at(37, pageDown, pageDown, pageDown, pageDown, pageDown, pageDown, pageDown, right, right, right, right, right)
	at(37, down)
	h.want(h.draw(), "38/38")
	if h.a.set.top == 0 {
		t.Error("it does not scroll")
	}
	at(37%columns, pageUp, pageUp, pageUp, pageUp, pageUp, pageUp, pageUp)
	area := h.a.stickerSet.areas[2]
	h.click(area.Min.X, area.Min.Y)
	at(2)
	h.wheel(area.Min.X, area.Min.Y, 1)
	at(2 + columns)
	// Letters are not written to the chat behind it, and "q" closes.
	h.press("ф")
	if h.press("q"); h.a.set != nil || h.a.composer().GetText() != "" {
		t.Error("the keys went elsewhere")
	}
	h.press(enter)
	x, y, _, _ := h.a.history.GetRect()
	if h.click(x, y); h.a.set != nil {
		t.Error("a click beside it does not close it")
	}
}

// A set kept shows without Telegram; one that is not says why, and is asked for
// again. A link leads to a set too.
func TestStickerSetLoads(t *testing.T) {
	h, store, _ := newSetHarness(t, 3, onItself)
	store.err = errors.New("OFFLINE")
	h.press(up)
	h.want(h.press(enter), "Загрузка")
	h.settle()
	h.want(h.draw(), "OFFLINE", "Ctrl+R")
	store.err = nil
	h.press(ctrlR)
	h.settle()
	h.want(h.draw(), "Коты · 3 стикера")
	h.press(escape)

	store.err, store.kept = errors.New("OFFLINE"), true
	h.press(enter)
	h.wait("the kept one is not shown", func() bool { return h.a.set.pack != nil && h.a.set.err != nil })
	h.wantNot(h.draw(), "OFFLINE")
	h.press(escape)
	store.err = nil
	h.a.openLink("https://t.me/addstickers/Cats")
	h.a.setFocus()
	h.wait("the link opens nothing", func() bool { return h.a.set != nil && h.a.set.fresh })
	if store.ref.ShortName != "Cats" || h.a.set.at != 0 {
		t.Errorf("asked for %+v", store.ref)
	}
}

// By characters and by sixels a set is still, and in the narrowest chat it has a
// sticker at least.
func TestStickerSetStill(t *testing.T) {
	h, _, screen := newSetHarness(t, 9, func(s *pixelScreen) tcell.Screen { return sixelScreen{s} })
	h.press(up, enter)
	h.wait("nothing is drawn", func() bool { return blocks(h.draw()) > 20 })
	if _, reels := screen.sent(); reels != 0 {
		t.Error("it plays by sixels")
	}
	for _, size := range []image.Point{{minWidth, minHeight}, {40, 12}, {200, 60}} {
		h.screen.SetSize(size.X, size.Y)
		h.draw()
	}
}
