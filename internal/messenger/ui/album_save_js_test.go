// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall/js"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

type albumExportStore struct{ *mockstore.Store }

func (s albumExportStore) Media(_ context.Context, m model.Message) ([]byte, error) {
	return []byte("GIF89a"), nil
}

func (s albumExportStore) Download(_ context.Context, m model.Message, dir string, _ func(int64, int64)) (string, error) {
	if m.Media.ID == "broken" {
		return "", errors.New("unavailable")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, m.Media.ID)
	return path, os.WriteFile(path, []byte(m.Media.ID), 0600)
}

func TestBrowserAlbum(t *testing.T) {
	fs := js.Global().Get("fs")
	if fs.Get("readFileSync").Type() != js.TypeFunction {
		t.Skip("uses Node's synchronous file read to inspect the ZIP at handoff")
	}
	previous := fs.Get("download")
	var calls int
	var path, name string
	var data []byte
	download := js.FuncOf(func(_ js.Value, args []js.Value) any {
		calls++
		path, name = args[0].String(), args[1].String()
		buf := fs.Call("readFileSync", path)
		data = make([]byte, buf.Length())
		js.CopyBytesToGo(data, buf)
		return nil
	})
	defer download.Release()
	fs.Set("download", download)
	defer fs.Set("download", previous)

	p := newChatPage(albumExportStore{mockstore.New(time.Now(), 0)}, func() {})
	defer p.ownFiles().Close()
	var parts []model.Message
	for i, id := range []string{"photo", "first", "second", "private"} {
		parts = append(parts, model.Message{
			Key: model.MessageKey{ChatID: 1, MessageID: model.MessageID(i + 1)}, Date: time.Date(2026, 1, 2, 12, 0, 0, 0, time.Local),
			Kind: model.MessageFile, NoForwards: id == "private",
			Media: &model.MessageMedia{ID: id, FileName: "same.bin"},
		})
	}
	parts[0].Kind = model.MessagePhoto
	p.saveAlbum(parts, localization.For("en"))
	p.files.wg.Wait()
	if calls != 1 || name != "album_2026-01-02_12-00-00_1.zip" || p.mediaError != nil || !strings.Contains(p.notice, name) {
		t.Fatalf("downloads %d, name %q, notice %q, error %v", calls, name, p.notice, p.mediaError)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("temporary ZIP remains", err)
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"01_" + photoFileName(parts[0]) + ".gif", "02_same.bin", "03_same.bin"}
	if len(archive.File) != len(want) {
		t.Fatalf("%d files", len(archive.File))
	}
	for i, entry := range archive.File {
		r, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(r)
		r.Close()
		if err != nil || entry.Name != want[i] || string(content) != []string{"GIF89a", "first", "second"}[i] {
			t.Fatalf("entry %q, content %q, error %v", entry.Name, content, err)
		}
	}
	parts[2].Media.ID = "broken"
	p.saveAlbum(parts, localization.For("en"))
	p.files.wg.Wait()
	if calls != 1 || p.mediaError == nil {
		t.Fatalf("failed album: %d downloads, error %v", calls, p.mediaError)
	}
}
