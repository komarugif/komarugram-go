// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/terminal"
)

// emojiStore has custom emoji: a red square, for id 2 in the color of the
// text, and none for id 404.
type emojiStore struct {
	*oneStore
	mu    sync.Mutex
	asked []int64
}

func (s *emojiStore) CustomEmoji(_ context.Context, id int64) (model.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, id)
	if id == 404 {
		return model.Message{}, errors.New("no such emoji")
	}
	return model.Message{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "square", MIMEType: "image/png", TextColor: id == 2}}, nil
}

func (s *emojiStore) Media(context.Context, model.Message) ([]byte, error) {
	im := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for y := 10; y < 90; y++ {
		for x := 10; x < 90; x++ {
			im.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	var out bytes.Buffer
	err := png.Encode(&out, im)
	return out.Bytes(), err
}

func customEmoji(text, part string, id int64) model.Entity {
	e := entity("emoji", text, part)
	e.DocumentID = id
	return e
}

func newEmojiHarness(t *testing.T, on func(*terminal.Screen) tcell.Screen, entities ...model.Entity) (*harness, *emojiStore) {
	const text = "раз 😀 два ❤ три 👨‍👩‍👧 всё"
	store := &emojiStore{oneStore: &oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Text: text, Entities: entities,
			Reactions: []model.Reaction{{Emoji: "👍", Count: 5}, {DocumentID: 1, Count: 7}}},
	}}}
	h := newHarnessOn(t, store, nil, on)
	h.open("Мама")
	return h, store
}

// row is the first row of the history with the words.
func (h *harness) row(words string) string {
	h.t.Helper()
	for _, row := range strings.Split(h.draw(), "\n") {
		if strings.Contains(row, words) {
			return strings.TrimSpace(row[strings.Index(row, "│")+len("│"):])
		}
	}
	h.t.Fatalf("no %q in\n%s", words, h.draw())
	return ""
}

func emojiEntities() []model.Entity {
	const text = "раз 😀 два ❤ три 👨‍👩‍👧 всё"
	return []model.Entity{customEmoji(text, "😀", 1), customEmoji(text, "❤", 2), customEmoji(text, "👨‍👩‍👧", 404)}
}

// Custom emoji are pictures of two cells, with the ordinary ones there until
// they come, and the words about them stay where they are.
func TestCustomEmoji(t *testing.T) {
	var screen *pixelScreen
	h, store := newEmojiHarness(t, func(s *terminal.Screen) tcell.Screen {
		screen = &pixelScreen{Screen: s}
		return screen
	}, emojiEntities()...)
	before := h.row("раз")
	if before != "15:00 раз 😀 два ❤  три 👨‍👩‍👧 всё" {
		t.Errorf("at first %q", before)
	}
	h.want(h.draw(), "◆  7  👍 5")
	for range 3 {
		h.settle()
	}
	cellOf, _ := new(terminal.Graphic).Cell(0, 0)
	cell := cellOf[:len("\U0010eeee")]
	after := h.row("раз")
	if n := strings.Count(after, cell); n != 4 || !strings.Contains(after, "👨‍👩‍👧 всё") {
		t.Errorf("%d cells of pictures in %q", n, after)
	}
	if terminal.Width(before) != 6+len([]rune("раз "))+2+len([]rune(" два "))+2+len([]rune(" три "))+2+len([]rune(" всё")) {
		t.Errorf("%q is %d cells wide", before, terminal.Width(before))
	}
	if n := strings.Count(h.row("👍"), cell); n != 2 {
		t.Errorf("%d cells of the reaction's picture", n)
	}
	// Each is asked for and sent once, however many there are and frames.
	h.draw()
	slices.Sort(store.asked)
	if !slices.Equal(store.asked, []int64{1, 2, 404}) || len(screen.sizes) != 2 || screen.sizes[0] != image.Pt(20, 20) {
		t.Errorf("asked for %v, sent %v", store.asked, screen.sizes)
	}
}

// Where there are no pixels an emoji is the ordinary one, and nothing is asked.
func TestCustomEmojiWithoutPixels(t *testing.T) {
	h, store := newEmojiHarness(t, func(s *terminal.Screen) tcell.Screen { return s }, emojiEntities()...)
	if got := h.row("раз"); got != "15:00 раз 😀 два ❤ три 👨‍👩‍👧 всё" {
		t.Errorf("%q", got)
	}
	h.want(h.draw(), "◆ 7  👍 5")
	if len(store.asked) != 0 {
		t.Errorf("asked for %v", store.asked)
	}
}

// Under a spoiler nothing of an emoji shows.
func TestCustomEmojiUnderASpoiler(t *testing.T) {
	const text = "раз 😀 два ❤ три 👨‍👩‍👧 всё"
	h, store := newEmojiHarness(t, func(s *terminal.Screen) tcell.Screen { return &pixelScreen{Screen: s} },
		customEmoji(text, "😀", 3), entity("spoiler", text, "раз 😀 два"))
	h.settle() // The reaction's.
	h.wantNot(h.draw(), "😀")
	if slices.Contains(store.asked, 3) {
		t.Error("what is under the spoiler is asked for")
	}
	h.press(up, ctrlP)
	h.settle()
	h.draw()
	if !slices.Contains(store.asked, 3) {
		t.Error("uncovered, it is not drawn")
	}
}

// groundScreen shows pictures by sixels, and tells the color behind the text
// when it is not nil.
type groundScreen struct {
	sixelScreen
	ground color.Color
}

func (s groundScreen) TextColors() (text, ground color.Color) { return color.White, s.ground }

// Sixels have nothing transparent: the color of the terminal is behind an emoji,
// and without it there is none.
func TestCustomEmojiBySixels(t *testing.T) {
	var screen *pixelScreen
	_, store := newEmojiHarness(t, func(s *terminal.Screen) tcell.Screen {
		return groundScreen{sixelScreen{&pixelScreen{Screen: s}}, nil}
	}, emojiEntities()...)
	if len(store.asked) != 0 {
		t.Error("drawn over nothing")
	}
	ground := color.RGBA{10, 20, 30, 255}
	h, _ := newEmojiHarness(t, func(s *terminal.Screen) tcell.Screen {
		screen = &pixelScreen{Screen: s}
		return groundScreen{sixelScreen{screen}, ground}
	}, emojiEntities()[1])
	h.settle()
	h.settle()
	if len(screen.sizes) != 2 {
		t.Fatalf("%d sent", len(screen.sizes))
	}
	if got := color.RGBAModel.Convert(screen.last.At(0, 0)); got != ground {
		t.Errorf("behind it is %v", got)
	}
}

func TestStickerStills(t *testing.T) {
	var s stickers
	defer s.close()
	for name, kind := range map[string]string{"sample.tgs": "application/x-tgsticker", "circle.webm": "video/webm"} {
		data, err := os.ReadFile("../../../assets/stickers/" + name)
		if err != nil {
			t.Fatal(err)
		}
		im, err := s.still(context.Background(), &model.MessageMedia{ID: name, MIMEType: kind}, data, image.Pt(20, 20), 0)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if size := im.Bounds().Size(); max(size.X, size.Y) != 20 || !shows(im) {
			t.Errorf("%s is %v, shows %v", name, size, shows(im))
		}
	}
	s.close()
	if s.lottie != nil || s.vp9 != nil {
		t.Error("the decoders are kept")
	}
	if _, err := s.still(context.Background(), &model.MessageMedia{ID: "bad", MIMEType: "application/x-tgsticker"}, []byte("{"), image.Pt(20, 20), 0); err == nil {
		t.Error("no sticker is taken for one")
	}
}

func TestTint(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 2, 1))
	im.SetRGBA(0, 0, color.RGBA{255, 255, 255, 255})
	im.SetRGBA(1, 0, color.RGBA{0, 0, 0, 128})
	tint(im, color.RGBA{200, 100, 0, 255})
	if a, b := im.RGBAAt(0, 0), im.RGBAAt(1, 0); a != (color.RGBA{200, 100, 0, 255}) || b != (color.RGBA{100, 50, 0, 128}) {
		t.Errorf("tinted to %v and %v", a, b)
	}
}

// listEmojiStore has custom emoji everywhere one line of a text shows.
type listEmojiStore struct{ *emojiStore }

const emojiLine = "ура 😀 да"

func (s listEmojiStore) FolderDialogs() []model.Chat {
	chats := s.emojiStore.FolderDialogs()
	i := slices.IndexFunc(chats, func(c model.Chat) bool { return c.Title == "Анна Смирнова" })
	chats[i].Last = model.Preview{Text: emojiLine, Entities: []model.Entity{customEmoji(emojiLine, "😀", 1)}}
	return chats
}

func (s listEmojiStore) Folders() []model.Folder {
	const title = "Все 😀"
	folders := slices.Clone(s.emojiStore.Folders())
	folders[1].Title, folders[1].TitleEntities = title, []model.Entity{customEmoji(title, "😀", 1)}
	return folders
}

func (s listEmojiStore) SearchResults() model.SearchResults {
	return model.SearchResults{Messages: []model.FoundMessage{{Chat: s.FolderDialogs()[0], Message: s.messages[0]}}}
}

func newListEmojiHarness(t *testing.T, on func(*terminal.Screen) tcell.Screen) *harness {
	photo := newPhotoStore(t, 1, 1).messages[0]
	photo.Key.MessageID, photo.Text, photo.Entities = 1, emojiLine, []model.Entity{customEmoji(emojiLine, "😀", 1)}
	return newHarnessOn(t, listEmojiStore{&emojiStore{oneStore: &oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		photo,
		{Key: model.MessageKey{MessageID: 2}, Date: testNow, Text: "ответ", ReplyToMessageID: 1},
	}}}}, nil, on)
}

// emojiCount is how many custom emoji the screen shows.
func emojiCount(screen string) int {
	cellOf, _ := new(terminal.Graphic).Cell(0, 0)
	return strings.Count(screen, cellOf[:len("\U0010eeee")]) / emojiCells.X
}

// Custom emoji show in the texts of one line too: the last messages and the
// folders of the list, quotes, what a search found, and under a picture.
func TestCustomEmojiOnOneLine(t *testing.T) {
	h := newListEmojiHarness(t, func(s *terminal.Screen) tcell.Screen { return &pixelScreen{Screen: s} })
	h.want(h.draw(), "ура 😀 да", "Все 😀")
	h.settle()
	screen := h.draw()
	if n := emojiCount(screen); n != 2 || strings.Contains(screen, "😀") {
		t.Errorf("%d in the list:\n%s", n, screen)
	}
	h.want(screen, "ура ", " да")

	// The message and its quote.
	h.open("Мама")
	if n := emojiCount(h.row("│ Анна:")); n != 1 {
		t.Errorf("%d in the quote:\n%s", n, h.draw())
	}
	if n := emojiCount(h.draw()); n != 2 {
		t.Errorf("%d in the chat:\n%s", n, h.draw())
	}
	h.press(up, up, enter)
	if h.a.shown == nil {
		t.Fatal("no picture is open")
	}
	if n := emojiCount(h.row("ура")); n != 1 {
		t.Errorf("%d under the picture:\n%s", n, h.draw())
	}
	h.press(escape, escape, escape, escape)
	h.press("/", "/", "ура")
	// Beside the two of the chat, which is there still.
	if n := emojiCount(h.draw()); n != 3 {
		t.Errorf("%d found:\n%s", n, h.draw())
	}
}

// What a cut leaves of an emoji is nothing, and the marks someone else wrote
// are no emoji.
func TestEmojiMarks(t *testing.T) {
	h := newListEmojiHarness(t, func(s *terminal.Screen) tcell.Screen { return &pixelScreen{Screen: s} })
	h.draw()
	h.settle()
	words := func(l line) (out string) {
		for _, s := range l {
			out += s.text
		}
		return out
	}
	one := h.a.oneLine(emojiLine, []model.Entity{customEmoji(emojiLine, "😀", 1)})
	if terminal.Width(one) != terminal.Width(emojiLine) {
		t.Errorf("%d cells wide, %d at first", terminal.Width(one), terminal.Width(emojiLine))
	}
	for w := range terminal.Width(one) + 1 {
		if got := words(h.a.emojiLine(terminal.Cut(one, w), plain)); terminal.Width(got) > w || strings.ContainsFunc(got, isEmojiMark) {
			t.Errorf("cut to %d it is %q", w, got)
		}
	}
	forged := string([]rune{firstEmojiMark, emojiMarkEnd}) + " 😀"
	if got := h.a.oneLine(forged, []model.Entity{customEmoji(forged, "😀", 1)}); strings.Count(got, string(firstEmojiMark)) != 1 {
		t.Errorf("a forged mark is taken: %q", got)
	}
	if got := words(h.a.emojiLine(string([]rune{firstEmojiMark + 900, emojiMarkEnd}), plain)); strings.TrimSpace(got) != "" {
		t.Errorf("a mark of nothing is %q", got)
	}
}

func TestOneLineWithoutPixels(t *testing.T) {
	h := newListEmojiHarness(t, func(s *terminal.Screen) tcell.Screen { return s })
	h.want(h.draw(), "ура 😀 да", "Все 😀")
}
