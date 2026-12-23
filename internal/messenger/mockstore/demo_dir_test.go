// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"bytes"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

// demoDirOf is a directory with files, by their names.
func demoDirOf(t *testing.T, files map[string][]byte) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "my files")
	for name, data := range files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func readDemo(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../../assets/stickers/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDemoDir(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, gradient(300, 200)); err != nil {
		t.Fatal(err)
	}
	tgs, webm := readDemo(t, "sample.tgs"), readDemo(t, "circle.webm")
	dir := demoDirOf(t, map[string][]byte{
		"a.png":         picture.Bytes(),
		"notes.txt":     []byte("hello"),
		"broken.webm":   []byte("no video"),
		"empty.txt":     nil,
		".hidden":       []byte("x"),
		".git/config":   []byte("x"),
		"pack/one.tgs":  tgs,
		"pack/two.webm": webm,
	})
	s := New(time.Now(), 0)
	if s.HasDir() {
		t.Fatal("a directory before one was given")
	}
	if err := s.UseDir(dir); err != nil {
		t.Fatal(err)
	}
	want := []struct {
		name string
		kind model.MessageKind
		w, h int
		data []byte
	}{
		{"a.png", model.MessagePhoto, 300, 200, picture.Bytes()},
		{"broken.webm", model.MessageFile, 0, 0, []byte("no video")},
		{"notes.txt", model.MessageFile, 0, 0, []byte("hello")},
		{"one.tgs", model.MessageSticker, 512, 512, tgs},
		{"two.webm", model.MessageSticker, 512, 512, webm},
	}
	h := s.History(DemoDirChat)
	if len(h.Messages) != len(want) {
		t.Fatalf("%d messages, want %d: %+v", len(h.Messages), len(want), h.Messages)
	}
	for i, m := range h.Messages {
		w := want[i]
		if m.Media.FileName != w.name || m.Kind != w.kind || m.Media.Width != w.w || m.Media.Height != w.h {
			t.Errorf("message %d is %s, kind %v, %dx%d; want %+v", i, m.Media.FileName, m.Kind, m.Media.Width, m.Media.Height, w)
		}
		if data, err := s.Media(t.Context(), m); err != nil || !bytes.Equal(data, w.data) {
			t.Errorf("%s: %d bytes read, %v", w.name, len(data), err)
		}
		r, size, done, err := s.MediaStream(t.Context(), m)
		if err != nil {
			t.Errorf("%s: %v", w.name, err)
			continue
		}
		got := make([]byte, size)
		if _, err := r.ReadAt(got, 0); err != nil || !bytes.Equal(got, w.data) {
			t.Errorf("%s: streamed %d bytes, %v", w.name, size, err)
		}
		done()
	}
	if !hasChat(s, DemoDirChat, "my files") {
		t.Error("no chat of the directory in the list")
	}
	if pinned := s.PinnedMessages(DemoDirChat); len(pinned) != 0 {
		t.Errorf("messages pinned over the files: %v", pinned)
	}
	page, err := s.Picker(t.Context(), model.PickerRequest{Tab: model.PickerStickers})
	if err != nil {
		t.Fatal(err)
	}
	if p := page.Packs[0]; p.Title != "pack" || len(p.Items) != 2 {
		t.Errorf("the first pack is %q of %d stickers", p.Title, len(p.Items))
	}
}

func hasChat(s *Store, id int64, title string) bool {
	for _, c := range s.Chats() {
		if c.ID == id && c.Title == title {
			return true
		}
	}
	return false
}

// A file named as one of the demo's is shown in its place, and the rest of the
// demo stays as it was.
func TestDemoDirInPlaceOfTheDemos(t *testing.T) {
	s := New(time.Now(), 0)
	if err := s.UseDir(demoDirOf(t, map[string][]byte{"stickers/sample.tgs": []byte("mine")})); err != nil {
		t.Fatal(err)
	}
	media := func(id string) ([]byte, error) {
		return s.Media(t.Context(), model.Message{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: id}})
	}
	if data, err := media("demo/tgs"); err != nil || string(data) != "mine" {
		t.Errorf("the demo's sticker is %q, %v", data, err)
	}
	if data, err := media("demo/photo"); err != nil || len(data) == 0 {
		t.Errorf("the demo's photo: %d bytes, %v", len(data), err)
	}
}

func TestDemoDirRefused(t *testing.T) {
	file := filepath.Join(demoDirOf(t, map[string][]byte{"a.txt": []byte("a")}), "a.txt")
	for name, dir := range map[string]string{"missing": filepath.Join(t.TempDir(), "none"), "a file": file, "empty": t.TempDir()} {
		s := New(time.Now(), 0)
		err := s.UseDir(dir)
		if err == nil || s.HasDir() {
			t.Errorf("%s: %v, taken %v", name, err, s.HasDir())
		}
		if name == "empty" && !errors.Is(err, errDirEmpty) {
			t.Errorf("empty: %v", err)
		}
	}
}
