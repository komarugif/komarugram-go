// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"image"
	"slices"
	"strings"
	"testing"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// albumStore is a photoStore whose photos are one album, the first with the
// words "подпись", between two messages.
func albumStore(t *testing.T, n int) *photoStore {
	s := newPhotoStore(t, n, n)
	for i := range s.messages {
		m := &s.messages[i]
		m.Key.MessageID, m.GroupedID, m.Text = model.MessageID(i+10), 7, ""
	}
	s.messages[0].Text = "подпись"
	s.messages = slices.Insert(s.messages, 0, model.Message{Key: model.MessageKey{MessageID: 1}, Date: testNow, Text: "до альбома"})
	s.messages = append(s.messages, model.Message{Key: model.MessageKey{MessageID: 50}, Date: testNow, Text: "после альбома"})
	s.loaded = len(s.messages)
	return s
}

func (h *harness) chosen(id model.MessageID) {
	h.t.Helper()
	if got := h.a.chat.selected; got != id {
		h.t.Errorf("chose %d, want %d", got, id)
	}
}

// An album is one message, its parts beside one another; the keys go through
// messages up and down, and through the parts of one sideways.
func TestAlbumIsOneMessage(t *testing.T) {
	var opened []model.MessageID
	h := newHarness(t, albumStore(t, 3), func(o *Options) {
		o.Preferences.SetTerminal(preferences.Terminal{PicturesInWindow: true})
		o.View = func(_ Store, m model.Message, known []model.Message) error {
			if len(known) != 5 {
				t.Errorf("the viewer knows %d messages", len(known))
			}
			opened = append(opened, m.Key.MessageID)
			return nil
		}
	})
	screen := h.open("Мама")
	h.want(screen, "15:00 [Фото] [Фото] [Фото]")
	if n := strings.Count(screen, "15:00"); n != 3 {
		t.Errorf("%d messages, want 3:\n%s", n, screen)
	}
	h.press(up)
	h.chosen(50)
	h.press(up)
	h.chosen(12)
	h.want(h.press(left), "← → вложение")
	h.chosen(11)
	h.press(left, left)
	h.chosen(10)
	h.press(right, enter)
	h.press(up)
	h.chosen(1)
	h.press(down)
	h.chosen(10)
	h.press(down)
	h.chosen(50)
	// With no album chosen the arrows are the field's.
	h.press(escape, "аб")
	if k := h.a.composerKey(h.a.composer(), keys[left]); k == nil {
		t.Error("the field did not get its key")
	}
	if !slices.Equal(opened, []model.MessageID{11}) {
		t.Errorf("opened %v", opened)
	}
}

func TestAlbumTakesClicks(t *testing.T) {
	h := newHarness(t, albumStore(t, 3), nil)
	h.open("Мама")
	x, y := h.find("[Фото] [Фото]")
	h.click(x+8, y)
	if h.a.shown == nil || h.a.shown.message().Key.MessageID != 11 || len(h.a.shown.items) != 3 {
		t.Fatal("a click on the second photo did not open it among the album's")
	}
	h.settle()
	h.press(escape)
	h.chosen(11)
	h.clickOn("подпись")
	h.chosen(0)
	h.clickOn("подпись")
	h.chosen(10)
}

// The pictures of an album are side by side, in rows as wide as the chat lets
// them be, and the history does not move as they come.
func TestAlbumPictures(t *testing.T) {
	store := albumStore(t, 3)
	h := newHarness(t, store, func(o *Options) {
		o.Preferences.SetTerminal(preferences.Terminal{PicturesInHistory: true})
	})
	loading := h.open("Мама")
	for range 3 {
		h.settle()
	}
	screen := h.draw()
	rowOf := func(screen, text string) int {
		before, _, _ := strings.Cut(screen, text)
		return strings.Count(before, "\n")
	}
	if rowOf(loading, "подпись") != rowOf(screen, "подпись") {
		t.Errorf("the history moved as the pictures came:\n%s\n%s", loading, screen)
	}
	if blocks(screen) < 100 || len(store.automatic) != 3 || slices.Contains(store.automatic, false) {
		t.Fatalf("asked for %v:\n%s", store.automatic, screen)
	}
	areas := h.a.chat.media[1]
	if len(areas) != 3 {
		t.Fatalf("%d parts", len(areas))
	}
	for i, area := range areas {
		if i > 0 && (area.at.Min.Y != areas[0].at.Min.Y || area.at.Min.X <= areas[i-1].at.Max.X-1) {
			t.Errorf("part %d is at %v after %v", i, area.at, areas[i-1].at)
		}
		if area.at.Dy() < 3 {
			t.Errorf("part %d has no picture: %v", i, area.at)
		}
	}
	// Nothing is drawn between them.
	for y := areas[0].at.Min.Y; y < areas[0].at.Max.Y; y++ {
		if row := h.a.chat.rows[1][y]; row.at(areas[0].at.Max.X) != " " || row.at(areas[1].at.Max.X) != " " {
			t.Errorf("row %d has %q and %q between the pictures", y, row.at(areas[0].at.Max.X), row.at(areas[1].at.Max.X))
		}
	}
	// In a narrow chat they go on in more rows, and none is cut.
	h.screen.SetSize(42, 30)
	h.draw()
	areas = h.a.chat.media[1]
	if areas[0].at.Min.Y == areas[2].at.Min.Y || areas[1].at.Min.Y != areas[2].at.Min.Y {
		t.Errorf("in a narrow chat the parts are at %v, %v, %v", areas[0].at, areas[1].at, areas[2].at)
	}
	for _, area := range areas {
		if area.at.Max.X > h.a.chat.w-1 {
			t.Errorf("a part at %v leaves a chat of %d", area.at, h.a.chat.w)
		}
	}
}

// A spoiler covers its own part, until a click on it or the key for all.
func TestAlbumSpoilers(t *testing.T) {
	store := albumStore(t, 2)
	store.messages[1].MediaSpoiler, store.messages[2].MediaSpoiler = true, true
	h := newHarness(t, store, func(o *Options) {
		o.Preferences.SetTerminal(preferences.Terminal{PicturesInHistory: true})
	})
	screen := h.open("Мама")
	if blocks(screen) != 0 || len(store.automatic) != 0 {
		t.Fatalf("pictures under spoilers show:\n%s", screen)
	}
	// Each fills the room its picture is to take.
	areas := h.a.chat.media[1]
	size := func(area mediaArea, mark func(string) bool) (n int) {
		for y := area.at.Min.Y + 1; y < area.at.Max.Y; y++ {
			for x := area.at.Min.X; x < area.at.Max.X; x++ {
				if mark(h.a.chat.rows[1][y].at(x)) {
					n++
				}
			}
		}
		return n
	}
	var covered []int
	for _, area := range areas {
		n := size(area, func(c string) bool { return c == string(spoilerMark) })
		if n < 50 {
			t.Fatalf("%d cells of %v are filled:\n%s", n, area.at, screen)
		}
		covered = append(covered, n)
	}
	h.clickOn("[Фото")
	if h.a.shown != nil || !h.a.chat.revealed[10] || h.a.chat.revealed[11] {
		t.Errorf("a click uncovered %v", h.a.chat.revealed)
	}
	h.press(up, up, ctrlP)
	if !h.a.chat.revealed[10] || !h.a.chat.revealed[11] {
		t.Errorf("the key uncovered %v", h.a.chat.revealed)
	}
	h.settle()
	h.settle()
	h.draw()
	for i, area := range h.a.chat.media[1] {
		if n := size(area, func(c string) bool { return c != " " }); area.at.Min != areas[i].at.Min || n != covered[i] {
			t.Errorf("part %d is %d cells at %v, was covered by %d at %v", i, n, area.at.Min, covered[i], areas[i].at.Min)
		}
	}
	h.press(ctrlP)
	if h.a.chat.revealed[10] || h.a.chat.revealed[11] {
		t.Errorf("the key covered all but %v", h.a.chat.revealed)
	}
}

// An album higher than the screen is gone through by its parts, each scrolled
// into sight.
func TestAlbumHigherThanTheScreen(t *testing.T) {
	store := albumStore(t, 3)
	for i := range 7 {
		m := store.messages[1+i%3]
		m.Key.MessageID, m.Text = model.MessageID(13+i), ""
		store.messages = slices.Insert(store.messages, len(store.messages)-1, m)
	}
	store.loaded = len(store.messages)
	h := newHarness(t, store, func(o *Options) {
		o.Preferences.SetTerminal(preferences.Terminal{PicturesInHistory: true})
	})
	h.screen.SetSize(100, 18)
	h.open("Мама")
	h.press(up, up)
	h.chosen(19)
	for id := model.MessageID(19); id >= 10; id-- {
		h.chosen(id)
		v := h.a.chat
		at, _, part := v.chosenStops()
		for _, s := range v.visible() {
			if area := v.media[at][part].at; s.index == at && (s.start+area.Min.Y < 0 || s.start+area.Max.Y > v.h) && id != 19 {
				t.Errorf("part %d at %v is out of sight, the album at %d of %d", id, area, s.start, v.h)
			}
		}
		h.press(left)
	}
	h.chosen(10)
}

// Files are a list, each with what is said of it, in one message.
func TestAlbumOfFiles(t *testing.T) {
	file := func(id model.MessageID, name, text string) model.Message {
		return model.Message{Key: model.MessageKey{MessageID: id}, Date: testNow, Kind: model.MessageFile, GroupedID: 7, Text: text,
			Media: &model.MessageMedia{ID: name, FileName: name}}
	}
	store := &oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{file(1, "a.txt", "первый"), file(2, "b.txt", "второй")}}
	store.messages[1].Deleted = true
	h := newHarness(t, store, nil)
	screen := h.open("Мама")
	last := -1
	for _, text := range []string{"a.txt", "первый", "b.txt", "🧹", "второй"} {
		at := strings.Index(screen, text)
		if at <= last {
			t.Errorf("%q is at %d, after %d:\n%s", text, at, last, screen)
		}
		last = at
	}
	if strings.Count(screen, "15:00") != 1 || strings.Count(screen, "🧹") != 1 {
		t.Errorf("not one message with one part deleted:\n%s", screen)
	}
}

// growingStore loads the older part of an album after the newer one.
type growingStore struct {
	*photoStore
	read []model.MessageID
}

func (s *growingStore) SetGhost(model.Ghost)                         {}
func (s *growingStore) Ghost() model.Ghost                           { return model.Ghost{} }
func (s *growingStore) SetOnline(bool)                               {}
func (s *growingStore) SendAction(int64, model.ChatAction)           {}
func (s *growingStore) MarkRead(_ int64, id model.MessageID, _ bool) { s.read = append(s.read, id) }

// The page before brings the start of an album: what is chosen and read stays,
// and all of the album is read.
func TestAlbumAcrossPages(t *testing.T) {
	store := &growingStore{photoStore: albumStore(t, 3)}
	store.messages = store.messages[:len(store.messages)-1]
	store.loaded = 2
	h := newHarness(t, store, nil)
	h.open("Мама")
	h.press(up, left)
	h.chosen(11)
	store.loaded = 4
	h.want(h.draw(), "[Фото] [Фото] [Фото]", "до альбома")
	h.chosen(11)
	h.press(left)
	h.chosen(10)
	if !slices.Contains(store.read, 12) || slices.Contains(store.read, 10) {
		t.Errorf("read %v", store.read)
	}
}

func TestAlbumRows(t *testing.T) {
	for _, c := range []struct {
		n, across int
		want      []int
	}{{1, 3, []int{1}}, {2, 3, []int{2}}, {3, 2, []int{1, 2}}, {4, 3, []int{2, 2}}, {5, 3, []int{2, 3}}, {10, 3, []int{2, 2, 3, 3}}, {3, 1, []int{1, 1, 1}}} {
		if got := albumRows(c.n, c.across); !slices.Equal(got, c.want) {
			t.Errorf("%d by %d: %v, want %v", c.n, c.across, got, c.want)
		}
	}
}

// Whatever the shapes and the room, a row fits in it, and the boxes are of one
// height.
func TestTileBoxes(t *testing.T) {
	for w := 1; w <= 72; w++ {
		for _, shapes := range [][]float64{{1}, {0.6, 1.8}, {1.8, 1.8, 1.8}, {0.6, 0.6, 0.6}} {
			labels := []int{6, 30, 14}[:len(shapes)]
			boxes, columns := tileBoxes(shapes, labels, w, 9, 0.5)
			total := len(shapes) - 1
			for i := range boxes {
				total += columns[i]
				if boxes[i].Y != boxes[0].Y || boxes[i].X > columns[i] || boxes[i].X < 1 {
					t.Fatalf("%v in %d: %v in columns %v", shapes, w, boxes, columns)
				}
			}
			if total > max(w, 2*len(shapes)-1) {
				t.Fatalf("%v in %d cells take %d", shapes, w, total)
			}
		}
	}
	if boxes, _ := tileBoxes([]float64{1.5, 1.5}, []int{6, 6}, 72, 9, 0.5); boxes[0] != image.Pt(27, 9) {
		t.Errorf("with room to spare %v", boxes)
	}
}
