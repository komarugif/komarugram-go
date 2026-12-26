// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/io/transfer"
)

func pasteData(typ, content string) transfer.DataEvent {
	return transfer.DataEvent{Type: typ, Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader(content)) }}
}

// fileURI uses URL slashes and keeps a Windows drive out of the URI scheme.
func fileURI(path string) *url.URL {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return &url.URL{Scheme: "file", Path: path}
}

// Ctrl+V in the message field reads files, then a picture, then text from
// the clipboard; files and pictures open the box for sending files.
func TestComposerPaste(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	h.click(150, 680)
	paste := func(event transfer.DataEvent) {
		t.Helper()
		h.router.Queue(key.Event{Name: "V", Modifiers: key.ModShortcut, State: key.Press})
		h.frame()
		types, ok := h.router.ClipboardRequested()
		if want := []string{clipboard.TypeURIList, clipboard.TypePNG, clipboard.TypeText}; !ok || !slices.Equal(types, want) {
			t.Fatalf("Ctrl+V read %v, %v", types, ok)
		}
		h.router.Queue(event)
		h.frame()
	}

	paste(pasteData(clipboard.TypeText, "hello"))
	if got := c.draft(1).editor.Text(); got != "hello" || c.draft(1).text != "hello" {
		t.Fatalf("pasted text %q", got)
	}

	dir := t.TempDir()
	file := filepath.Join(dir, "a b.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	paste(pasteData(clipboard.TypeURIList, fileURI(file).String()+"\r\n"))
	if !c.files.Shown() || len(c.files.files) != 1 || c.files.files[0].Path != file {
		t.Fatalf("pasted files: shown %v, %d", c.files.Shown(), len(c.files.files))
	}
	if got := c.files.caption.Text(); got != "hello" {
		t.Fatalf("caption %q", got)
	}
	h.frame()
	paste(pasteData(clipboard.TypeText, " there"))
	second := filepath.Join(dir, "second.txt")
	if err := os.WriteFile(second, []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}
	paste(pasteData(clipboard.TypeURIList, fileURI(second).String()+"\r\n"))
	if !c.files.Shown() || len(c.files.files) != 2 || c.files.files[0].Path != file || c.files.files[1].Path != second {
		t.Fatalf("after the second file: shown %v, %d files", c.files.Shown(), len(c.files.files))
	}
	if got := c.files.caption.Text(); got != "hello there" {
		t.Fatalf("caption after the second file %q", got)
	}
	if got := c.draft(1).editor.Text(); got != "hello" {
		t.Fatalf("message draft after pasting in the box %q", got)
	}
	c.files.close()
	h.frame()
	h.click(150, 680)

	// Links are not files: the picture or the text is read instead.
	h.router.Queue(key.Event{Name: "V", Modifiers: key.ModShortcut, State: key.Press})
	h.frame()
	h.router.ClipboardRequested()
	h.router.Queue(pasteData(clipboard.TypeURIList, "https://telegram.org\r\n"))
	h.frame()
	if types, ok := h.router.ClipboardRequested(); !ok || !slices.Equal(types, []string{clipboard.TypePNG, clipboard.TypeText}) {
		t.Fatalf("after links read %v, %v", types, ok)
	}
	h.router.Queue(pasteData(clipboard.TypeText, ""))
	h.frame()
	h.click(150, 680)

	var pic bytes.Buffer
	png.Encode(&pic, image.NewNRGBA(image.Rect(0, 0, 4, 3)))
	paste(pasteData(clipboard.TypePNG, pic.String()))
	if !c.files.Shown() || len(c.files.files) != 1 || filepath.Base(c.files.files[0].Path) != "image.png" {
		t.Fatalf("pasted picture: shown %v, %d", c.files.Shown(), len(c.files.files))
	}
	saved := c.files.files[0].Path
	if b, err := os.ReadFile(saved); err != nil || !bytes.Equal(b, pic.Bytes()) {
		t.Fatalf("saved picture: %v", err)
	}
	c.files.modal.Hide()
	h.frame()
	waitFor(t, "discarded clipboard picture directory to be removed", func() { h.frame() }, func() bool {
		_, err := os.Stat(filepath.Dir(saved))
		return os.IsNotExist(err)
	})
}

func TestLocalPaths(t *testing.T) {
	dir := t.TempDir()
	want := []string{filepath.Join(dir, "a b.png"), filepath.Join(dir, "c")}
	local := fileURI(want[1])
	local.Host = "localhost"
	list := "# copied\r\n" + fileURI(want[0]).String() + "\r\n" + local.String() + "\r\n"
	if got := localPaths(list); !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	if got := localPaths(fileURI(want[0]).String() + "\r\nhttps://telegram.org\r\n"); got != nil {
		t.Fatalf("a list with a link gave %q", got)
	}
}

// A native attachment can also have a text representation. Asking Gio for
// it as well would paste the Finder display name into the draft.
func TestComposerNativePaste(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	h.click(150, 680)
	paste := func(typ string, content []byte) {
		t.Helper()
		c.clipboardAttachment = func() (string, []byte) { return typ, content }
		h.router.Queue(key.Event{Name: "V", Modifiers: key.ModShortcut, State: key.Press})
		h.frame()
		_, requested := h.router.ClipboardRequested()
		if requested != (typ == "") {
			t.Fatalf("Gio clipboard request after %q: %v", typ, requested)
		}
	}
	paste("", nil)
	h.router.Queue(pasteData(clipboard.TypeText, "caption"))
	h.frame()
	path := filepath.Join(t.TempDir(), "тест #1.txt")
	if err := os.WriteFile(path, []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	paste(clipboard.TypeURIList, []byte(fileURI(path).String()))
	if !c.files.Shown() || len(c.files.files) != 1 || c.files.files[0].Path != path {
		t.Fatal("native file did not open the attachment box")
	}
	h.frame()
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewNRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	paste(clipboard.TypePNG, pic.Bytes())
	if len(c.files.files) != 2 || c.files.caption.Text() != "caption" {
		t.Fatal("pasting a picture should keep the file and caption")
	}
	if data, err := os.ReadFile(c.files.files[1].Path); err != nil || !bytes.Equal(data, pic.Bytes()) {
		t.Fatalf("native picture: %v", err)
	}
	c.files.close()
}

// The name of a file another app or a page gave is anything at all: its copy
// stays in the directory made for it.
func TestCopyPath(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	t.Setenv("TMP", temp)
	for name, want := range map[string]string{
		"кот.jpg": "кот.jpg", "../../a.db": ".._.._a.db", `..\b`: ".._b", "..": "file", "": "file", "/": "_",
	} {
		path, err := copyPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(path) != want || filepath.Dir(filepath.Dir(path)) != temp {
			t.Errorf("%q is copied to %s", name, path)
		}
	}
}
