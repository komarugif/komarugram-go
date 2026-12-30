// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/terminal"
)

// faceStore is two chats, of which the first has a photo, wide and blue.
type faceStore struct{ *oneStore }

const withPhoto, withLetters = 2, -7

func (s faceStore) FolderDialogs() []model.Chat {
	return []model.Chat{
		{ID: withPhoto, Kind: model.KindUser, Title: "Анна Смирнова", LastTime: testNow, Last: model.Preview{Text: "привет"}},
		{ID: withLetters, Kind: model.KindGroup, Title: "Клуб", LastTime: testNow, Last: model.Preview{Text: "[red]до встречи"}},
	}
}

func (s faceStore) Folders() []model.Folder { return nil }

func (s faceStore) Avatar(id int64) (model.Message, bool) {
	return model.Message{Kind: model.MessagePhoto, Media: &model.MessageMedia{ID: "face"}}, id == withPhoto
}

func (s faceStore) Media(context.Context, model.Message) ([]byte, error) {
	im := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for i := range im.Pix {
		im.Pix[i] = []uint8{0, 0, 255, 255}[i%4]
	}
	var out bytes.Buffer
	err := png.Encode(&out, im)
	return out.Bytes(), err
}

func newFaceHarness(t *testing.T, avatars bool, on func(*terminal.Screen) tcell.Screen) *harness {
	return newHarnessOn(t, faceStore{&oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, SenderID: withPhoto, SenderName: "Анна", Text: "раз"},
		{Key: model.MessageKey{MessageID: 2}, Date: testNow, SenderID: withPhoto, SenderName: "Анна", Text: "два"},
	}}}, func(o *Options) { o.Preferences.SetTerminal(preferences.Terminal{Avatars: avatars}) }, on)
}

// picturedCells counts the cells of pictures.
func picturedCells(screen string) int {
	cellOf, _ := new(terminal.Graphic).Cell(0, 0)
	return strings.Count(screen, cellOf[:len("\U0010eeee")])
}

// Avatars are beside the chats of the list, beside the name of the chat open,
// and in a group beside its members' names: letters until a photo comes, and
// where there is none.
func TestAvatars(t *testing.T) {
	var screen *pixelScreen
	h := newFaceHarness(t, true, func(s *terminal.Screen) tcell.Screen {
		screen = &pixelScreen{Screen: s}
		return screen
	})
	// The plates of characters come first, in the room there will be.
	first := h.draw()
	h.want(first, " АС  Анна Смирнова", "     привет", " К   Клуб", "     [red]до встречи")
	x, y := h.find("АС")
	if _, _, style, _ := h.screen.GetContent(x, y); style == tcell.StyleDefault {
		t.Error("the plate has no color")
	}
	for range 3 {
		h.settle() // The photo, its letters and those of the group.
	}
	shown := h.draw()
	if n := picturedCells(shown); n != 2*listAvatar.X*listAvatar.Y {
		t.Fatalf("%d cells of avatars:\n%s", n, shown)
	}
	h.want(shown, "Анна Смирнова", "Клуб")
	if len(screen.sizes) != 3 || !slices.Contains(screen.sizes, image.Pt(40, 40)) {
		t.Errorf("sent %v", screen.sizes)
	}

	h.press(down, enter)
	for range 3 {
		h.settle()
	}
	shown = h.draw()
	// The name of the chat, and the one name over both messages.
	if n := picturedCells(shown); n != 2*listAvatar.X*listAvatar.Y+2*lineAvatar.X {
		t.Errorf("%d cells of avatars with a group open:\n%s", n, shown)
	}
}

// They are not there unless asked for, nor without pixels.
func TestNoAvatars(t *testing.T) {
	pixel := func(s *terminal.Screen) tcell.Screen { return &pixelScreen{Screen: s} }
	h := newFaceHarness(t, false, pixel)
	if s := h.draw(); picturedCells(s) != 0 || strings.Contains(s, "АС") {
		t.Errorf("avatars by default:\n%s", s)
	}
	h.want(h.press("s", enter), "[ ] Аватары")
	h.press(down, down, down, down, down, down, enter)
	if !h.a.Preferences.Global().Terminal.Avatars {
		t.Errorf("not turned on:\n%s", h.draw())
	}
	h = newFaceHarness(t, true, func(s *terminal.Screen) tcell.Screen { return s })
	h.wantNot(h.draw(), "АС")
	h.wantNot(h.press("s", enter), "Аватары")
	// Sixels need what is behind the text.
	h = newFaceHarness(t, true, func(s *terminal.Screen) tcell.Screen {
		return groundScreen{sixelScreen{&pixelScreen{Screen: s}}, nil}
	})
	h.wantNot(h.draw(), "АС")
}

// A click on an avatar is one on its chat.
func TestMouseOnAnAvatar(t *testing.T) {
	h := newFaceHarness(t, true, func(s *terminal.Screen) tcell.Screen { return &pixelScreen{Screen: s} })
	_, y := h.find("Клуб")
	h.click(2, y+1)
	if h.a.chat == nil || h.a.chat.chat.Title != "Клуб" {
		t.Error("the chat did not open")
	}
}

func TestCutRound(t *testing.T) {
	square := image.NewRGBA(image.Rect(0, 0, 60, 30))
	for i := range square.Pix {
		square.Pix[i] = 255
	}
	circle := cutRound(square, 30, preferences.AvatarRound)
	if circle.RGBAAt(0, 0).A != 0 || circle.RGBAAt(15, 15).A != 255 || circle.RGBAAt(15, 0).A == 0 {
		t.Error("it is no circle")
	}
	if whole := cutRound(square, 30, 0); whole.RGBAAt(0, 0).A != 255 {
		t.Error("a square has no corners")
	}
}

func TestAvatarLetters(t *testing.T) {
	shade := color.RGBA{10, 20, 30, 255}
	count := func(letters string, side int) (n int) {
		im, err := lettersOn(letters, shade, side)
		if err != nil {
			t.Fatal(err)
		}
		for y := range side {
			for x := range side {
				if r, _, _, _ := im.At(x, y).RGBA(); r > 0x8000 {
					n++
				}
			}
		}
		return n
	}
	if one, two := count("Ж", 40), count("ЖЯ", 40); one < 40 || two < one+20 {
		t.Errorf("%d and %d pixels of letters", one, two)
	}
	if count("ЖЯ", 16) != count("Ж", 16) {
		t.Error("two letters where one is read")
	}
	if n := count("漢", 40); n != 0 {
		t.Errorf("%d pixels of a letter the font lacks", n)
	}
}
