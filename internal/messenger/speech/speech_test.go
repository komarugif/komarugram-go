// SPDX-License-Identifier: Unlicense OR MIT

package speech_test

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"komarugram/internal/messenger/speech"
	"komarugram/internal/messenger/speech/speechtest"
	"komarugram/pkg/asr"
	"komarugram/pkg/audio"
)

// The catalog built in has every model whole, and English and Russian among them.
func TestBuiltinCatalog(t *testing.T) {
	c := speech.Builtin()
	ids := map[string]bool{}
	files := []speech.File{c.VAD, c.Paragraphs, c.Languages}
	for _, m := range c.Models {
		if m.ID == "" || ids[m.ID] || len(m.Languages) == 0 {
			t.Errorf("model %+v", m)
		}
		ids[m.ID] = true
		files = append(files, m.File)
	}
	for _, f := range files {
		if f.Name == "" || !strings.HasPrefix(f.URL, "https://") || strings.Contains(f.URL, "/main/") || f.Size <= 0 || len(f.SHA256) != 64 {
			t.Errorf("file %+v", f)
		}
	}
	m, ok := c.Model("en-ru-uk")
	if !ok || !m.Has("ru-RU") || !m.Has("EN") || m.Has("ko") {
		t.Errorf("the model of Russian: %+v", m)
	}
}

func model(t *testing.T, s *speech.Service, id string) speech.Model {
	t.Helper()
	m, ok := s.Catalog().Model(id)
	if !ok {
		t.Fatalf("no model %s", id)
	}
	return m
}

// What all models need is downloaded with the first and goes with the last.
func TestInstallAndRemove(t *testing.T) {
	s, _, server := speechtest.New(t)
	ru, ko := model(t, s, "ru-en"), model(t, s, "ko")
	all := s.DownloadSize(ru)
	var last, total int64
	if err := s.Install(t.Context(), ru, func(done, of int64) { last, total = done, of }); err != nil {
		t.Fatal(err)
	}
	if last != all || total != all || all <= ru.File.Size {
		t.Errorf("told %d of %d, of %d", last, total, all)
	}
	if got := s.State(ru); !got.Installed || got.Outdated || s.State(ko).Installed || s.DownloadSize(ko) != ko.File.Size {
		t.Errorf("after one: %+v, another %+v of %d", got, s.State(ko), s.DownloadSize(ko))
	}
	if err := s.Install(t.Context(), ko, nil); err != nil {
		t.Fatal(err)
	}
	for path, n := range server.Asked {
		if n != 1 {
			t.Errorf("%s was downloaded %d times", path, n)
		}
	}
	if err := s.Remove(ru); err != nil || s.State(ru).Installed || !s.State(ko).Installed {
		t.Fatalf("the other model after one went: %+v (%v)", s.State(ko), err)
	}
	if err := s.Remove(ko); err != nil || s.DownloadSize(ko) != all-ru.File.Size+ko.File.Size {
		t.Fatalf("something is left of the last model (%v)", err)
	}
}

// A file that is not the catalog's is not kept, and neither is half of one.
func TestInstallChecksFiles(t *testing.T) {
	s, _, server := speechtest.New(t)
	m := model(t, s, "ko")
	for path, b := range server.Files {
		if strings.HasSuffix(m.File.URL, path) {
			server.Files[path] = append(slices.Clone(b[:len(b)-1]), b[len(b)-1]^1)
		}
	}
	if err := s.Install(t.Context(), m, nil); err == nil || s.State(m).Installed {
		t.Fatalf("a file changed on its way was taken (%v)", err)
	}
	server.Hold = make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	ru := model(t, s, "ru-en")
	go func() { done <- s.Install(ctx, ru, func(int64, int64) { cancel() }) }()
	if err := <-done; !errors.Is(err, context.Canceled) || s.State(ru).Installed {
		t.Fatalf("a download cancelled: %v", err)
	}
}

// The model of an older catalog works until the newer one takes its place.
func TestOutdatedModel(t *testing.T) {
	_, _, server := speechtest.New(t)
	dir := t.TempDir()
	c := speech.Catalog{VAD: server.File("vad.onnx", "1"), Paragraphs: server.File("par.tpar", "1"), Languages: server.File("lid.bin", "1"),
		Models: []speech.Model{{ID: "a", Languages: []string{"ru"}, File: server.File("a.tzf", "old")}}}
	old := speech.New(dir, c, nil)
	if err := old.Install(t.Context(), c.Models[0], nil); err != nil {
		t.Fatal(err)
	}
	c.Models = []speech.Model{{ID: "a", Languages: []string{"ru"}, File: server.File("a.tzf", "new")}}
	s := speech.New(dir, c, nil)
	if got := s.State(c.Models[0]); !got.Installed || !got.Outdated || !s.Ready(speech.Choice{Model: "a"}) {
		t.Fatalf("the older model: %+v", got)
	}
	if err := s.Install(t.Context(), c.Models[0], nil); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if got := s.State(c.Models[0]); got.Outdated || len(entries) != 4 {
		t.Fatalf("after the update: %+v, %d files", got, len(entries))
	}
}

// silence is a sound of some seconds.
type silence struct{ left int }

func sound(d time.Duration) *silence { return &silence{int(d * asr.InputRate / time.Second)} }

func (s *silence) Read(out []audio.Frame) (int, error) {
	n := min(len(out), s.left)
	if s.left -= n; n == 0 {
		return 0, io.EOF
	}
	return n, nil
}
func (*silence) SeekSample(int64) error { return nil }
func (*silence) Position() int64        { return 0 }

func installed(t *testing.T, id string) (*speech.Service, *speechtest.Fake) {
	t.Helper()
	s, fake, _ := speechtest.New(t)
	if err := s.Install(t.Context(), model(t, s, id), nil); err != nil {
		t.Fatal(err)
	}
	return s, fake
}

// The language of a recording is the one chosen, or the one heard, or, not heard
// well, the likely one.
func TestTranscribeLanguage(t *testing.T) {
	for _, tc := range []struct {
		name, chosen, heard, likely, want string
		sure                              float32
	}{
		{"chosen", "en", "ru", "ru", "en", 1},
		{"heard", "", "en", "ru", "en", .9},
		{"unsure", "", "en", "ru-RU", "ru", .2},
		{"silence", "", "", "de", "ru", 0},
		{"no longer there", "uk", "en", "ru", "en", .9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, fake := installed(t, "ru-en")
			fake.Language, fake.Sure = tc.heard, tc.sure
			pieces := 0
			words, err := s.Transcribe(t.Context(), speech.Choice{Model: "ru-en", Language: tc.chosen}, tc.likely, sound(40*time.Second), func([]asr.Word) { pieces++ })
			if err != nil {
				t.Fatal(err)
			}
			_, _, spoken := fake.Told()
			if !slices.Equal(spoken, []string{tc.want}) || len(words) < 78 || pieces < 30 {
				t.Errorf("read in %v: %d words in %d pieces", spoken, len(words), pieces)
			}
		})
	}
}

// Speech is listened to again from its beginning once another language is heard
// in it, which the next dictation begins with.
func TestDictationChangesLanguage(t *testing.T) {
	s, fake := installed(t, "ru-en")
	fake.Language, fake.Sure = "en", .8
	say := func(seconds int) string {
		t.Helper()
		d, err := s.Dictate(t.Context(), speech.Choice{Model: "ru-en"}, "ru")
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		for range 2 * seconds {
			if err := d.Push(t.Context(), make([]int16, asr.InputRate/2)); err != nil {
				t.Fatal(err)
			}
		}
		if err := d.Finish(t.Context()); err != nil {
			t.Fatal(err)
		}
		return d.Text()
	}
	text := say(5)
	// 0.8 is not enough after a second and a half, but is after three.
	if _, _, spoken := fake.Told(); !slices.Equal(spoken, []string{"ru", "en"}) {
		t.Fatalf("listened to in %v", spoken)
	}
	if n := len(strings.Fields(text)); n < 9 || n > 10 {
		t.Errorf("%d words of five seconds: %s", n, text)
	}
	say(1)
	if _, _, spoken := fake.Told(); spoken[len(spoken)-1] != "en" {
		t.Errorf("the next one began in %s", spoken[len(spoken)-1])
	}
}

// One engine serves all at once, and goes after a while, with its model changed,
// or once it failed.
func TestEngineLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		fake := &speechtest.Fake{}
		s := speechtest.Installed(t, dir, fake)
		ru, ko := speech.Choice{Model: "ru-en", Language: "ru"}, speech.Choice{Model: "ko"}
		dictate := func(c speech.Choice) *speech.Dictation {
			t.Helper()
			d, err := s.Dictate(t.Context(), c, "")
			if err != nil {
				t.Fatal(err)
			}
			return d
		}
		count := func(what string, opened, closed int) {
			t.Helper()
			if o, c, _ := fake.Told(); o != opened || c != closed {
				t.Fatalf("%s: %d opened, %d closed", what, o, c)
			}
		}
		a, b := dictate(ru), dictate(ru)
		a.Close()
		count("two at once", 1, 0)
		other := dictate(ko)
		count("the first model still in use", 2, 0)
		b.Close()
		count("nobody uses the first", 2, 1)
		other.Close()
		time.Sleep(time.Minute)
		dictate(ko).Close()
		time.Sleep(119 * time.Second)
		count("used again meanwhile", 2, 1)
		time.Sleep(2 * time.Second)
		count("idle", 2, 2)
		d := dictate(ko)
		fake.Set(func(f *speechtest.Fake) { f.Err = errors.New("trap") })
		if err := d.Push(t.Context(), make([]int16, asr.InputRate)); err == nil {
			t.Fatal("the failure was not told")
		}
		d.Close()
		count("failed", 3, 3)
		fake.Set(func(f *speechtest.Fake) { f.Err = nil })
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := s.Transcribe(ctx, ko, "", sound(time.Second), nil); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		count("one given up is not a failure", 4, 3)
	})
}
