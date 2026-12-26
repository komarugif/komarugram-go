// SPDX-License-Identifier: Unlicense OR MIT

package chatmedia

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/player"
)

type textSource struct{}

func (textSource) Media(_ context.Context, m model.Message) ([]byte, error) {
	return []byte("file " + m.Media.ID), nil
}

// An app handed a file reads it for as long as no other is handed over: the
// client is not told when it is done.
func TestHandOver(t *testing.T) {
	m := New(textSource{}, func() {})
	defer m.Close()
	failed := make(chan error, 4)
	handed := make(chan string, 1)
	give := func(id string, start time.Duration) string {
		t.Helper()
		msg := model.Message{Kind: model.MessageVideo, Media: &model.MessageMedia{ID: id, MIMEType: "video/mp4", FileName: id + ".mp4"}}
		m.handOver(msg, start, func(err error) { failed <- err }, func(source string, media player.Media) error {
			if media.Title != id+".mp4" || media.MIME != "video/mp4" || media.Audio || media.Start != start {
				t.Errorf("told %+v", media)
			}
			handed <- source
			return nil
		})
		select {
		case source := <-handed:
			return source
		case err := <-failed:
			t.Fatal(err)
		case <-time.After(10 * time.Second):
			t.Fatal("nothing handed over")
		}
		return ""
	}
	read := func(url string) (string, error) {
		r, err := http.Get(url)
		if err != nil {
			return "", err
		}
		defer r.Body.Close()
		data, err := io.ReadAll(r.Body)
		return string(data), err
	}
	first := give("1", time.Second)
	for range 2 {
		if got, err := read(first); got != "file 1" {
			t.Fatalf("the first file is %q, %v", got, err)
		}
	}
	second := give("2", -1)
	if got, err := read(second); got != "file 2" {
		t.Fatalf("the second file is %q, %v", got, err)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := read(first); err != nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the first file is still served")
		}
	}
	refused := errors.New("no app")
	m.handOver(model.Message{Media: &model.MessageMedia{ID: "3"}}, 0, func(err error) { failed <- err }, func(string, player.Media) error { return refused })
	if err := <-failed; !errors.Is(err, refused) {
		t.Errorf("a refusal is told as %v", err)
	}
	if got, err := read(second); got != "file 2" {
		t.Errorf("a refusal stopped the file before: %q, %v", got, err)
	}
}
