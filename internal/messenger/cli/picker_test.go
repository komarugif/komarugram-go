// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"fmt"
	"image"
	"maps"
	"os"
	"slices"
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

const (
	f2                  = "<f2>"
	ctrlLeft, ctrlRight = "<ctrl+left>", "<ctrl+right>"
	homeKey, endKey     = "<home>", "<end>"
)

func init() {
	keys[f2] = tcell.NewEventKey(tcell.KeyF2, 0, 0)
	keys[ctrlLeft] = tcell.NewEventKey(tcell.KeyLeft, 0, tcell.ModCtrl)
	keys[ctrlRight] = tcell.NewEventKey(tcell.KeyRight, 0, tcell.ModCtrl)
	keys[homeKey] = tcell.NewEventKey(tcell.KeyHome, 0, 0)
	keys[endKey] = tcell.NewEventKey(tcell.KeyEnd, 0, 0)
}

// pickStore has sets of custom emoji and of stickers, GIFs, and what was sent.
type pickStore struct {
	fileStore
	mu      sync.Mutex
	asked   []model.PickerRequest
	sent    []model.OutgoingMessage
	fail    error
	refused model.SendKind
}

func pickItems(kind string, n int) (out []model.PickerItem) {
	for i := range n {
		id := fmt.Sprintf("%s/%d", kind, i)
		item := model.PickerItem{ID: id, Emoji: "🐈", Media: model.Message{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: id, MIMEType: "application/x-tgsticker", Width: 512, Height: 512}}}
		switch kind {
		case "custom":
			item.Custom, item.DocumentID = true, int64(100+i)
			item.Media.Media.Width, item.Media.Media.Height = 100, 100
		case "gif", "found":
			item.Emoji = ""
			item.Media = model.Message{Kind: model.MessageGIF, Media: &model.MessageMedia{ID: id, MIMEType: "video/mp4", Width: 200 + i%3*100, Height: 200}}
		}
		out = append(out, item)
	}
	return out
}

func (s *pickStore) Picker(_ context.Context, r model.PickerRequest) (page model.PickerPage, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, r)
	switch {
	case r.Tab == model.PickerGIF && r.Query != "" && r.Offset == "":
		page.Items, page.Next = pickItems("found", 9), "9"
	case r.Tab == model.PickerGIF && r.Query != "":
		page.Items = []model.PickerItem{{ID: "last", Media: pickItems("gif", 1)[0].Media}}
	case r.Tab == model.PickerGIF:
		page.Items = pickItems("gif", 12)
	case r.Tab == model.PickerEmoji:
		page.Packs = []model.PickerPack{{ID: 1, Title: "Коты", Items: pickItems("custom", 30)}}
		if r.Query != "" {
			page.Items = pickItems("custom", 2)
		}
	default:
		page.Recent = pickItems("recent", 3)
		page.Packs = []model.PickerPack{{ID: 2, Title: "Первый", Items: pickItems("one", 40)}, {ID: 3, Title: "Второй", Items: pickItems("two", 7)}}
		page.Featured = []model.PickerPack{{ID: 4, Title: "Чужой", Items: pickItems("more", 5), Ref: model.StickerSetRef{Type: "id", ID: 4}}}
	}
	return page, nil
}

func (s *pickStore) StickerSet(_ context.Context, ref model.StickerSetRef) (model.StickerSet, error) {
	return model.StickerSet{Ref: ref, Title: "Чужой", Items: pickItems("more", 25)}, nil
}

func (s *pickStore) SetStickerSetInstalled(context.Context, model.StickerSetRef, bool) error {
	return errors.New("not to be called")
}

func (s *pickStore) CustomEmoji(_ context.Context, id int64) (model.Message, error) {
	return pickItems("custom", int(id-99))[id-100].Media, nil
}

func (s *pickStore) QueueMessage(_ context.Context, _ int64, m model.OutgoingMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail == nil {
		s.sent = append(s.sent, m)
	}
	return s.fail
}
func (s *pickStore) RetryOutgoing(model.MessageKey)  {}
func (s *pickStore) CancelOutgoing(model.MessageKey) {}

type pickHarness struct {
	*harness
	store  *pickStore
	screen *pixelScreen
}

func newPickHarness(t *testing.T, w, h int, on func(*pixelScreen) tcell.Screen) pickHarness {
	t.Helper()
	data, err := os.ReadFile("../../../assets/stickers/sample.tgs")
	if err != nil {
		t.Fatal(err)
	}
	p := pickHarness{store: &pickStore{fileStore: fileStore{&oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Text: "привет"}}}, data}}, screen: new(pixelScreen)}
	p.harness = newHarnessOn(t, p.store, nil, func(s *terminal.Screen) tcell.Screen {
		p.screen.Screen = s
		if on == nil {
			return s
		}
		return on(p.screen)
	})
	p.a.film = func(filmSource) (openFilm, func(), error) {
		return func(_ context.Context, at time.Duration) (film, error) {
			return &testFilm{frames: 20, at: int(at / motionStep)}, nil
		}, func() {}, nil
	}
	p.harness.screen.SetSize(w, h)
	p.draw()
	p.open("Мама")
	return p
}

// loaded opens the picker, or waits for its page.
func (p pickHarness) loaded() string {
	p.t.Helper()
	if !p.a.picker.open {
		p.press(f2)
	}
	p.wait("the picker has no page", func() bool { return p.a.picker.loaded && !p.a.picker.loading })
	return p.draw()
}

func (p pickHarness) chosen() string {
	t, _ := p.a.pickerView.chosen()
	return t.item.ID
}

// The picker has a column of its own where there is room for one, and lies over
// the chat where there is not; it opens where there is a field, and closes by
// the same key.
func TestPickerOpens(t *testing.T) {
	h := newPickHarness(t, 160, 40, nil)
	screen := h.loaded()
	h.want(screen, "Эмодзи", "Стикеры", "GIF", "Поиск…", "Смайлы и люди", "😀", "> Сообщение…", "Esc закрыть")
	if x, y, w, height := h.a.pickerView.GetRect(); !h.a.picker.docked || x+w != 160 || y != 1 || height != 38 {
		t.Errorf("docked %v at %d,%d, %d×%d", h.a.picker.docked, x, y, w, height)
	}
	if h.press(f2); h.a.picker.open {
		t.Error("F2 does not close it")
	}
	h.press(escape, f2)
	if !h.a.picker.open || !h.a.inChat {
		t.Error("from the list, with the field in sight, it does not open")
	}
	h.press(escape)

	h.harness.screen.SetSize(100, 30)
	h.draw()
	h.want(h.loaded(), "Смайлы и люди", "> Сообщение…")
	if h.a.picker.docked || !h.a.pickerView.has(98, 26) {
		t.Errorf("docked %v, the frame is elsewhere", h.a.picker.docked)
	}
	h.press(escape)
	h.a.ReadOnly = true
	h.want(h.press(f2), "можно написать сообщение")
	if h.a.picker.open {
		t.Error("it opens with nothing to write in")
	}
}

// The picker leaves its column before the chat is narrower than the columns
// about it.
func TestPickerLeavesChatRoom(t *testing.T) {
	h := newPickHarness(t, 160, 40, nil)
	h.loaded()
	docked := 0
	for w := 160; w >= bothWidth; w-- {
		h.harness.screen.SetSize(w, 40)
		h.draw()
		for len(h.done) > 0 {
			h.settle()
		}
		if !h.a.picker.docked {
			continue
		}
		docked++
		_, _, chat, _ := h.a.opened.GetRect()
		_, _, list, _ := h.a.listed.GetRect()
		if _, _, picker, _ := h.a.pickerView.GetRect(); chat < list || chat < picker {
			t.Errorf("%d columns: %d of the chat between %d and %d", w, chat, list, picker)
		}
	}
	if docked == 0 {
		t.Error("the picker is never docked")
	}
}

// An emoji goes into the field where the cursor is, and the picker stays; a
// custom one is one character there, and is told to Telegram by an entity.
func TestPickerPutsEmoji(t *testing.T) {
	h := newPickHarness(t, 160, 40, onItself)
	h.press("аб", left)
	h.loaded()
	h.press(enter)
	if got := h.a.composer().GetText(); got != "а😀б" || !h.a.picker.open {
		t.Fatalf("the field has %q", got)
	}
	// The set is the group after the seven sections.
	h.press(homeKey)
	for h.a.pickerView.list.groups[h.a.pickerView.list.tiles[h.a.picker.at].group].title != "Коты" {
		h.press(ctrlRight)
	}
	h.press(right, enter, enter)
	field := h.a.composer()
	text, entities := h.a.written(field.GetText())
	if text != "а😀🐈🐈б" || len(entities) != 2 || entities[1] != (model.Entity{Kind: model.EntityEmoji, Offset: 5, Length: 2, DocumentID: 101}) {
		t.Fatalf("%q with %+v", text, entities)
	}
	h.press(escape, backspace)
	if text, entities := h.a.written(field.GetText()); text != "а😀🐈б" || len(entities) != 1 {
		t.Errorf("after a deletion %q with %+v", text, entities)
	}
	// Its picture is over the field.
	h.wait("it is not drawn", func() bool { return strings.ContainsRune(h.draw(), '\U0010eeee') })
	// What was not sent comes back with it.
	h.store.fail = errors.New("FLOOD")
	h.press(enter)
	h.wait("it does not come back", func() bool { return field.GetText() != "" })
	h.store.fail = nil
	h.press(enter)
	h.wait("it is not sent", func() bool { h.store.mu.Lock(); defer h.store.mu.Unlock(); return len(h.store.sent) == 1 })
	if m := h.store.sent[0]; m.Text != "а😀🐈б" || len(m.Entities) != 1 || m.Entities[0].DocumentID != 101 {
		t.Errorf("sent %+v", m)
	}
}

// A sticker and a GIF are sent, and close the picker; the settings may ask first.
func TestPickerSends(t *testing.T) {
	h := newPickHarness(t, 160, 40, nil)
	h.loaded()
	h.press(tabKey)
	h.want(h.loaded(), "Недавние", "Первый")
	h.press(ctrlRight, enter)
	h.wait("the sticker is not sent", func() bool { h.store.mu.Lock(); defer h.store.mu.Unlock(); return len(h.store.sent) == 1 })
	if m := h.store.sent[0]; m.Item == nil || m.Item.ID != "one/0" || h.a.picker.open {
		t.Errorf("sent %+v, the picker is open %v", m, h.a.picker.open)
	}
	h.loaded()
	if h.press(homeKey); h.chosen() != "one/0" {
		t.Errorf("the recent begin with %q", h.chosen())
	}
	h.press(tabKey)
	h.loaded()
	h.a.Preferences.SetConfirmations(false, true)
	h.want(h.press(enter), "Отправить этот GIF?")
	h.press(escape)
	if n := len(h.store.sent); n != 1 || h.a.picker.open {
		t.Errorf("%d sent without a yes", n)
	}
	h.loaded()
	h.press(enter, enter)
	h.wait("the GIF is not sent", func() bool { h.store.mu.Lock(); defer h.store.mu.Unlock(); return len(h.store.sent) == 2 })
	if m := h.store.sent[1]; m.Item == nil || m.Item.Media.Kind != model.MessageGIF {
		t.Errorf("sent %+v", m)
	}
}

// What is written finds: the ordinary emoji at once, the rest by Telegram, page
// after page. Another tab starts without it.
func TestPickerSearches(t *testing.T) {
	h := newPickHarness(t, 160, 40, nil)
	h.loaded()
	screen := h.press("кот")
	h.want(screen, "Результаты поиска")
	if !slices.ContainsFunc(h.a.pickerView.list.tiles, func(t tile) bool { return t.item.Emoji == "🐈" && !t.item.Custom }) {
		t.Errorf("no cat:\n%s", screen)
	}
	h.wait("Telegram's do not come", func() bool {
		return slices.ContainsFunc(h.a.pickerView.list.tiles, func(t tile) bool { return t.item.Custom })
	})
	if last := h.store.asked[len(h.store.asked)-1]; last.Query != "кот" || h.a.composer().GetText() != "" {
		t.Errorf("asked for %+v", last)
	}
	h.press(backTab)
	h.want(h.loaded(), "Поиск…")
	h.press("cat")
	h.wait("the next page does not come", func() bool {
		n := len(h.a.pickerView.list.tiles)
		return n > 0 && h.a.pickerView.list.tiles[n-1].item.ID == "last"
	})
	if h.press("нет"); h.a.picker.query != "catнет" {
		t.Errorf("looks for %q", h.a.picker.query)
	}
}

// The keys and the mouse go about the list; a set not added comes in full once
// it is reached, and only the sticker chosen plays.
func TestPickerMoves(t *testing.T) {
	h := newPickHarness(t, 160, 40, onItself)
	h.a.Preferences.SetTerminal(preferences.Terminal{})
	h.loaded()
	h.press(tabKey)
	h.loaded()
	at := func(want string, keys ...string) {
		t.Helper()
		h.press(keys...)
		if got := h.chosen(); got != want {
			t.Fatalf("%v chose %q, not %q", keys, got, want)
		}
	}
	at("recent/0", left)
	at("recent/1", right)
	at("one/1", down)
	at("one/6", down)
	at("one/1", up)
	at("recent/1", up)
	at("one/0", ctrlRight)
	at("two/0", ctrlRight)
	at("one/0", ctrlLeft)
	at("one/30", pageDown)
	h.wait("the chosen does not play", func() bool {
		return slices.ContainsFunc(slices.Collect(maps.Values(h.a.pictures.kept)), func(one *picture) bool {
			return one.reel != nil && one.reel.item == "one/30" && one.reel.whole && one.rows != nil
		})
	})
	for _, one := range h.a.pictures.kept {
		if r := one.reel; r != nil && r.graphic != nil && r.held == (r.item == "one/30") {
			t.Errorf("%q: held %v", r.item, r.held)
		}
	}
	if h.a.picker.top == 0 {
		t.Error("it does not scroll")
	}
	at("more/4", endKey)
	h.wait("the set is not filled", func() bool { return h.a.picker.page.Featured[0].Complete })
	h.draw()
	at("more/24", endKey)
	view := h.a.pickerView
	h.click(view.ribbon[0].Min.X, view.ribbon[0].Min.Y)
	at("recent/0")
	h.wheel(view.body.Min.X+2, view.body.Min.Y+2, 1)
	at("one/0")
	// A click on the chat gives it the keys, and the picker stays.
	x, y, _, _ := h.a.history.GetRect()
	h.click(x+5, y+3)
	h.press("я")
	if !h.a.picker.open || h.a.picker.keys || h.a.composer().GetText() != "я" {
		t.Errorf("open %v, keys %v, the field has %q", h.a.picker.open, h.a.picker.keys, h.a.composer().GetText())
	}
	if h.press(f2); !h.a.picker.keys {
		t.Error("F2 does not give it the keys back")
	}
	h.click(view.tabs[2].Min.X, view.tabs[2].Min.Y)
	h.loaded()
	at("gif/0")
}

// In any size, and by sixels, it is safe to draw; the chat's own keys are found
// in the panel of commands too.
func TestPickerInAnySize(t *testing.T) {
	h := newPickHarness(t, 160, 40, func(s *pixelScreen) tcell.Screen { return sixelScreen{s} })
	h.press(f1, "пикер", enter)
	h.loaded()
	for range 3 {
		for w := 20; w < 180; w += 13 {
			for _, height := range []int{7, 8, 12, 40} {
				h.harness.screen.SetSize(w, height)
				h.draw()
				// What a frame leaves for after it, as where the keys go now.
				for len(h.done) > 0 {
					h.settle()
				}
				h.draw()
				if x, y, shown := h.harness.screen.GetCursor(); shown && (x >= w || y >= height) {
					t.Fatalf("%d×%d: the cursor is at %d,%d", w, height, x, y)
				}
			}
		}
		h.harness.screen.SetSize(160, 40)
		h.draw()
		if h.a.picker.open {
			h.press(tabKey)
			h.loaded()
		}
	}
	var last image.Rectangle
	for _, r := range h.a.pickerView.tabs {
		if r.Overlaps(last) {
			t.Error("the tabs lie over each other")
		}
		last = r
	}
}

// What a terminal would draw past its cells is left out: emoji too new to know
// how wide they are, and joined ones where it does not join them.
func TestPickerLeavesOutEmoji(t *testing.T) {
	items := []model.PickerItem{{Emoji: "😀"}, {Emoji: "3️⃣"}, {Emoji: "👨‍💻"}, {Emoji: "🇺🇦"}, {Emoji: "ab"}, {Emoji: "a"}}
	for joins, want := range map[bool]string{true: "😀3️⃣👨‍💻🇺🇦ab", false: "😀3️⃣ab"} {
		got := ""
		for _, item := range drawnEmoji(items, joins) {
			got += item.Emoji
		}
		if got != want {
			t.Errorf("joins %v: %q", joins, got)
		}
	}
}
