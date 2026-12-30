// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/model"
)

func init() {
	keys["⌫"] = tcell.NewEventKey(tcell.KeyBackspace2, 0, 0)
	keys["⌦"] = tcell.NewEventKey(tcell.KeyDelete, 0, 0)
	keys["←"] = tcell.NewEventKey(tcell.KeyLeft, 0, 0)
	keys["→"] = tcell.NewEventKey(tcell.KeyRight, 0, 0)
}

// writeFiles makes files of 1500 bytes and returns their paths.
func writeFiles(t *testing.T, names ...string) []string {
	t.Helper()
	dir := t.TempDir()
	for i, name := range names {
		names[i] = filepath.Join(dir, name)
		if err := os.WriteFile(names[i], make([]byte, 1500), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return names
}

func (p pickHarness) paste(text string) string {
	p.a.view.PasteHandler()(text, func(tview.Primitive) {})
	return p.draw()
}

func (p pickHarness) names() string {
	var names []string
	for _, f := range p.a.attachedTo().files {
		names = append(names, filepath.Base(f.path))
	}
	return strings.Join(names, " ")
}

// A path is told however a terminal or a file manager writes it, and a text that
// is not of files alone is a text.
func TestPastedFiles(t *testing.T) {
	paths := writeFiles(t, "a.txt", "my file.txt")
	a, spaced := paths[0], paths[1]
	address := (&url.URL{Scheme: "file", Path: filepath.ToSlash(spaced)}).String()
	if runtime.GOOS == "windows" {
		address = "file:///" + strings.TrimPrefix(address, "file://")
	}
	both := []string{a, spaced}
	for text, want := range map[string][]string{
		a: {a}, a + " ": {a}, spaced: {spaced}, a + "\n" + spaced + "\n": both, `"` + spaced + `" ` + a: {spaced, a}, address: {spaced},
		"": nil, " ": nil, "a.txt": nil, "look at " + a: nil, a + " " + a + ".no": nil, filepath.Dir(a): nil, `"` + a: nil, "file://host" + a: nil,
	} {
		var got []string
		for _, f := range pastedFiles(text) {
			got = append(got, f.path)
			if f.size != 1500 {
				t.Errorf("%q is of %d bytes", text, f.size)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	for text, want := range map[string][]string{
		`'/a b' /c `: {"/a b", "/c"}, `/a\ b\'s`: {"/a b's"}, `'/it'\''s'`: {"/it's"}, `"/a \"b\" \c"`: {`/a "b" \c`}, `'/a`: nil, `/a\`: nil,
	} {
		if got := shellWords(text, false); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
	if got := shellWords(`"C:\a b\c" C:\d's`, true); !slices.Equal(got, []string{`C:\a b\c`, `C:\d's`}) {
		t.Errorf("of Windows: %q", got)
	}
}

// Files go in a list over the field, which the arrows go to and from, and where
// Backspace takes one out and leaves the text.
func TestFilesOverTheField(t *testing.T) {
	h := newPickHarness(t, 100, 30, nil)
	paths := writeFiles(t, "a.txt", "b.txt", "c.txt")
	h.press("hi")
	h.want(h.paste("'"+strings.Join(paths, "' '")+"' "), "✗ a.txt 1.4 КБ   ✗ b.txt 1.4 КБ   ✗ c.txt 1.4 КБ", "> hi", "к файлам")
	h.paste(paths[0])
	if got := h.names(); got != "a.txt b.txt c.txt" {
		t.Fatalf("the files are %s", got)
	}
	f := h.a.attachedTo()
	if h.press("←", "←"); f.keys {
		t.Fatal("the list has the keys before the cursor is at the start")
	}
	h.want(h.press("←"), "Backspace")
	if _, _, shown := h.harness.screen.GetCursor(); !f.keys || f.at != 2 || shown {
		t.Fatalf("keys %v at %d, the cursor shown %v", f.keys, f.at, shown)
	}
	if h.press("←", "⌫"); h.names() != "a.txt c.txt" || f.at != 1 || h.a.composer().GetText() != "hi" {
		t.Fatalf("%s at %d, the text %q", h.names(), f.at, h.a.composer().GetText())
	}
	if h.press("→"); f.keys {
		t.Fatal("past the last file the list keeps the keys")
	}
	if h.press("←", "o"); f.keys || h.a.composer().GetText() != "ohi" {
		t.Fatalf("a letter: keys %v, the text %q", f.keys, h.a.composer().GetText())
	}
	h.a.composer().SetText("hi", false)
	if h.press("←", "⌦", "⌦"); f.keys || h.names() != "" {
		t.Fatalf("keys %v, %s left", f.keys, h.names())
	}
	if h.paste("/etc and more"); !strings.Contains(h.a.composer().GetText(), "/etc and more") {
		t.Errorf("a text came as %q", h.a.composer().GetText())
	}
}

// The files are sent together, the text as their caption, and come back when
// they are not.
func TestFilesAreSent(t *testing.T) {
	h := newPickHarness(t, 100, 30, nil)
	paths := writeFiles(t, "a.jpg", "b.txt")
	h.paste(strings.Join(paths, "\n"))
	h.store.fail = errors.New("no")
	h.press("hi", enter)
	h.wait("the files are not back", func() bool { return len(h.a.attachedTo().files) == 2 && h.a.composer().GetText() == "hi" })
	h.store.fail = nil
	h.press(enter)
	h.wait("nothing is sent", func() bool { h.store.mu.Lock(); defer h.store.mu.Unlock(); return len(h.store.sent) == 1 })
	m := h.store.sent[0]
	if m.Text != "hi" || m.Files == nil || m.Files.Documents || !m.Files.Group || !slices.Equal(m.Files.Paths, paths) {
		t.Errorf("sent %+v of %+v", m, m.Files)
	}
	if h.names() != "" || h.a.composer().GetText() != "" {
		t.Error("what was sent is still there")
	}
	h.paste(paths[1])
	h.press(enter)
	h.wait("a file alone is not sent", func() bool { h.store.mu.Lock(); defer h.store.mu.Unlock(); return len(h.store.sent) == 2 })
}

// Many files leave the chat its room, the one chosen shows, and a click on a
// cross takes that one out.
func TestManyFiles(t *testing.T) {
	h := newPickHarness(t, 80, 23, nil)
	var names []string
	for _, c := range "abcdefghijklmnopqrst" {
		names = append(names, strings.Repeat(string(c), 50)+".tar.gz")
	}
	h.want(h.paste(strings.Join(writeFiles(t, names...), "\n")), "20 файлов", "ttt")
	f := h.a.attachedTo()
	for range names {
		h.press("←")
	}
	if screen := h.draw(); f.at != 0 || !strings.Contains(screen, "✗ aaa") || !strings.Contains(screen, "….gz") {
		t.Errorf("at %d:\n%s", f.at, screen)
	}
	x, y, _, height := h.a.files.GetRect()
	if height != plainFilesRows {
		t.Errorf("%d rows", height)
	}
	click := func(x, y int) {
		h.a.mouse(tview.MouseLeftClick, tcell.NewEventMouse(x, y, tcell.Button1, 0))
		h.draw()
	}
	click(x+5, y+2)
	if !f.keys || f.at != 1 {
		t.Errorf("a click on a name chose %d", f.at)
	}
	if click(x, y+2); len(f.files) != 19 || strings.Contains(h.names(), "bbb") {
		t.Errorf("a click on a cross left %s", h.names())
	}
	for w := 24; w < 100; w += 7 {
		h.harness.screen.SetSize(w, 9)
		h.draw()
		for len(h.done) > 0 {
			h.settle()
		}
	}
}

// Photos show themselves over their names, and go together as photos, or as files
// once it is asked for; a file among them goes after.
func TestPhotosOverTheField(t *testing.T) {
	h := newPickHarness(t, 100, 40, nil)
	paths := writeFiles(t, "a.png", "b.txt", "c.png")
	for _, i := range []int{0, 2} {
		var data bytes.Buffer
		png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 200, 100)))
		if err := os.WriteFile(paths[i], data.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h.paste(strings.Join(paths, "\n"))
	f := h.a.attachedTo()
	h.wait("the pictures are not drawn", func() bool {
		drawn := 0
		for _, file := range f.files {
			if file.media != nil && file.read && h.a.drawn(file.message(), fileBox, false).rows != nil {
				drawn++
			}
		}
		return drawn == 2 && f.files[1].read
	})
	h.want(h.draw(), "[ ] Отправить как файлы", "✗ a.png")
	if len(f.shelves) != 1 || f.shelves[0].rows != fileBox.Y+1 || f.tiles[0].picture.X == 0 || f.tiles[1].picture.X != 0 {
		t.Errorf("laid out as %+v, %+v", f.shelves, f.tiles)
	}
	sent := func(n int) model.OutgoingMessage {
		h.wait("nothing is sent", func() bool { h.store.mu.Lock(); defer h.store.mu.Unlock(); return len(h.store.sent) == n })
		return h.store.sent[n-1]
	}
	h.press(enter)
	if m := sent(1); m.Files.Documents || !slices.Equal(m.Files.Paths, []string{paths[0], paths[2], paths[1]}) {
		t.Errorf("sent %+v", m.Files)
	}
	h.paste(paths[0])
	h.wait("the photo is not looked at", func() bool { return h.a.attachedTo().choosesWay() })
	h.want(h.press("←", " "), "[x] Отправить как файл")
	x, y, _, _ := h.a.files.GetRect()
	for range 2 {
		h.a.mouse(tview.MouseLeftClick, tcell.NewEventMouse(x, y, tcell.Button1, 0))
	}
	h.press(enter)
	if m := sent(2); !m.Files.Documents {
		t.Errorf("sent %+v", m.Files)
	}
	if h.a.attachedTo().documents {
		t.Error("the next ones start as files")
	}
}
