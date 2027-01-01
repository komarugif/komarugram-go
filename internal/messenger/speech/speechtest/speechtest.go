// SPDX-License-Identifier: Unlicense OR MIT

// Package speechtest stands for the models of speech and their recognizer in
// tests: a catalog of a server of its own, and a recognizer that hears a word in
// every half a second of sound, whatever it is.
package speechtest

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"komarugram/internal/messenger/speech"
	"komarugram/pkg/asr"
)

// Text is what the recognizer hears, over and over.
const Text = "Привет! Сегодня я расскажу, как мы готовили большой релиз и что из этого вышло."

// Fake is the recognizer of a test.
type Fake struct {
	mu sync.Mutex
	// Language and Sure are what Detect answers.
	Language string
	Sure     float32
	// Err fails every step from the next one on.
	Err error
	// Gate, if not nil, is read before each step: a test lets them go one by
	// one.
	Gate chan struct{}
	// Opened and Closed count the engines, and Spoken are the languages asked
	// for, in their order.
	Opened, Closed int
	Spoken         []string
}

// Set changes what the recognizer does.
func (f *Fake) Set(change func(f *Fake)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

// Told are the counts and the languages so far.
func (f *Fake) Told() (opened, closed int, spoken []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Opened, f.Closed, append([]string(nil), f.Spoken...)
}

func (f *Fake) step(ctx context.Context) error {
	f.mu.Lock()
	gate, err := f.Gate, f.Err
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

type engine struct{ f *Fake }

func (e engine) Detect(_ context.Context, pcm []float32, languages []string) (string, float32, error) {
	e.f.mu.Lock()
	defer e.f.mu.Unlock()
	return e.f.Language, e.f.Sure, e.f.Err
}

func (e engine) speak(language string) {
	e.f.mu.Lock()
	defer e.f.mu.Unlock()
	e.f.Spoken = append(e.f.Spoken, language)
}

func (e engine) Record(_ context.Context, language string) (speech.Recording, error) {
	e.speak(language)
	return &hearing{f: e.f}, nil
}

func (e engine) Listen(_ context.Context, language string) (speech.Session, error) {
	e.speak(language)
	return &session{hearing{f: e.f}}, nil
}

func (e engine) Close() {
	e.f.mu.Lock()
	defer e.f.mu.Unlock()
	e.f.Closed++
}

// hearing makes words of sound.
type hearing struct {
	f       *Fake
	samples int
	words   []asr.Word
}

func (h *hearing) Push(ctx context.Context, pcm []float32) ([]asr.Word, error) {
	if err := h.f.step(ctx); err != nil {
		return nil, err
	}
	h.samples += len(pcm)
	before := len(h.words)
	for all := strings.Fields(Text); len(h.words) < 2*h.samples/asr.Rate; {
		n := len(h.words)
		h.words = append(h.words, asr.Word{Text: all[n%len(all)], Start: float64(n) / 2, End: float64(n)/2 + .4})
	}
	return h.words[before:], nil
}

func (h *hearing) Finish(ctx context.Context) ([]asr.Word, error) { return nil, h.f.step(ctx) }
func (h *hearing) Close()                                         {}

type session struct{ hearing }

func (s *session) Push(ctx context.Context, pcm []float32) error {
	_, err := s.hearing.Push(ctx, pcm)
	return err
}
func (s *session) Finish(ctx context.Context) error { return s.f.step(ctx) }
func (s *session) Words() []asr.Word                { return s.words }

// Server is where the models of a test are downloaded from.
type Server struct {
	mu sync.Mutex
	// Files are what it gives, by their paths; Asked how often each was.
	Files map[string][]byte
	Asked map[string]int
	// Hold, if not nil, keeps the second half of each file till it is closed.
	Hold chan struct{}
	url  string
}

// File puts a file on the server, of content, gzipped.
func (s *Server) File(name, content string) speech.File {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, _ = z.Write([]byte(content))
	_ = z.Close()
	sum := sha256.Sum256(b.Bytes())
	s.mu.Lock()
	defer s.mu.Unlock()
	path := "/" + hex.EncodeToString(sum[:4]) + "/" + name + ".gz"
	s.Files[path] = b.Bytes()
	return speech.File{Name: name, URL: s.url + path, Size: int64(b.Len()), SHA256: hex.EncodeToString(sum[:])}
}

// New is a Service of a directory of the test's, with nothing downloaded, and what
// stands behind it. Its models are of Russian and English, of Uzbek in two
// scripts, and of Korean.
func New(t testing.TB) (*speech.Service, *Fake, *Server) {
	t.Helper()
	s := &Server{Files: map[string][]byte{}, Asked: map[string]int{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		b, ok := s.Files[r.URL.Path]
		s.Asked[r.URL.Path]++
		hold := s.Hold
		s.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		if hold != nil {
			_, _ = w.Write(b[:len(b)/2])
			w.(http.Flusher).Flush()
			b = b[len(b)/2:]
			select {
			case <-hold:
			case <-r.Context().Done():
				return
			}
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(server.Close)
	s.url = server.URL
	fake := &Fake{}
	catalog := speech.Catalog{VAD: s.File("vad.onnx", "vad"), Paragraphs: s.File("par.tpar", "par"), Languages: s.File("lid.bin", "lid"),
		Models: []speech.Model{
			{ID: "uz", Languages: []string{"uz-Latn", "uz-Cyrl"}, File: s.File("uz.tzf", "uz")},
			{ID: "ru-en", Languages: []string{"ru", "en"}, File: s.File("ru-en.tzf", "ru-en")},
			{ID: "ko", Languages: []string{"ko"}, File: s.File("ko.tzf", "ko")},
		}}
	return speech.New(t.TempDir(), catalog, fake.open), fake, s
}

// Installed is a Service of dir with the recognizer f, whose models of the ids are
// there, all of them for none: for a test on a clock of its own, which no server
// keeps. Its models are of Russian and English, of Uzbek in two scripts, and of
// Korean.
func Installed(t testing.TB, dir string, f *Fake, ids ...string) *speech.Service {
	t.Helper()
	file := func(name string, there bool) speech.File {
		sum := sha256.Sum256([]byte(name))
		file := speech.File{Name: name, URL: "https://localhost/" + name, Size: 33 << 20, SHA256: hex.EncodeToString(sum[:])}
		if there {
			if err := os.WriteFile(filepath.Join(dir, file.Kept()), []byte(name), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return file
	}
	any := len(ids) == 0 || ids[0] != ""
	catalog := speech.Catalog{VAD: file("vad.onnx", any), Paragraphs: file("par.tpar", any), Languages: file("lid.bin", any)}
	for _, m := range []speech.Model{
		{ID: "ru-en", Languages: []string{"en", "ru"}},
		{ID: "uz", Languages: []string{"uz-Latn", "uz-Cyrl"}},
		{ID: "ko", Languages: []string{"ko"}},
	} {
		m.File = file(m.ID+".tzf", len(ids) == 0 || slices.Contains(ids, m.ID))
		catalog.Models = append(catalog.Models, m)
	}
	return speech.New(dir, catalog, f.open)
}

func (f *Fake) open(context.Context, asr.Files) (speech.Recognizer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Opened++
	return engine{f}, nil
}
