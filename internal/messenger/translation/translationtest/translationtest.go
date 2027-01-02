// SPDX-License-Identifier: Unlicense OR MIT

// Package translationtest stands for the models that translate and their translator
// in tests: languages of a server of its own, and a translator that answers what it
// was told to, or the text with the language put before it.
package translationtest

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"komarugram/internal/messenger/modelstore"
	"komarugram/internal/messenger/translation"
	"komarugram/pkg/mt"
)

// Codes are the languages of the catalogs here.
var Codes = []string{"en", "ru", "pl", "de", "uk"}

// Fake is the translator of a test.
type Fake struct {
	mu sync.Mutex
	// Answers are the translations of texts as the model is given them; another
	// text is answered with "[into] " before it.
	Answers map[string]string
	// Err fails every text from the next one on.
	Err error
	// Gate, if not nil, is read before each text, after half of it was told.
	Gate chan struct{}
	// Opened and Closed count the engines, Loaded the pairs as "en-ru", and
	// Asked are the texts, in their order.
	Opened, Closed int
	Loaded, Asked  []string
}

// Set changes what the translator does, or reads what it was asked.
func (f *Fake) Set(change func(f *Fake)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

type engine struct{ f *Fake }

func (f *Fake) open(context.Context, string) (translation.Engine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Opened++
	return engine{f}, nil
}

func code(path string) string {
	name, _, _ := strings.Cut(filepath.Base(path), ".")
	name, _, _ = strings.Cut(name, "_")
	return name
}

func (e engine) Pair(_ context.Context, files mt.Files) (translation.Pair, error) {
	for _, path := range []string{files.FromWords, files.FromIn, files.IntoWords, files.IntoOut} {
		if _, err := os.Stat(path); err != nil {
			return nil, err
		}
	}
	if !strings.Contains(files.FromIn, "_in.") || !strings.Contains(files.IntoOut, "_out.") {
		return nil, errors.New("the files of a pair are mixed up")
	}
	e.f.mu.Lock()
	defer e.f.mu.Unlock()
	e.f.Loaded = append(e.f.Loaded, code(files.FromIn)+"-"+code(files.IntoOut))
	return pair{e.f, code(files.IntoOut)}, nil
}

func (e engine) Close() {
	e.f.mu.Lock()
	defer e.f.mu.Unlock()
	e.f.Closed++
}

type pair struct {
	f    *Fake
	into string
}

func (p pair) Translate(ctx context.Context, text string, told func(string)) (string, error) {
	p.f.mu.Lock()
	p.f.Asked = append(p.f.Asked, text)
	gate, err := p.f.Gate, p.f.Err
	out, ok := p.f.Answers[text]
	p.f.mu.Unlock()
	if !ok {
		out = "[" + p.into + "] " + text
	}
	if words := strings.Fields(out); told != nil && len(words) > 1 {
		told(strings.Join(words[:len(words)/2], " "))
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return out, err
}

func (pair) Close() {}

func catalog(file func(name, content string) modelstore.File) translation.Catalog {
	c := translation.Catalog{Core: file("core.ttpack", "core")}
	for _, code := range Codes {
		c.Languages = append(c.Languages, translation.Language{
			Code: code, Words: file(code+".ttpack", code), In: file(code+"_in.ttpack", code+" in"), Out: file(code+"_out.ttpack", code+" out"),
		})
	}
	return c
}

// Server is where the languages of a test are downloaded from.
type Server struct {
	mu    sync.Mutex
	files map[string][]byte
	// Hold, if not nil, keeps the second half of each file till it is closed, and
	// Fail has every file refused.
	Hold chan struct{}
	Fail bool
	// Asked is how often each path was asked for.
	Asked map[string]int
}

// Set changes what the server does.
func (s *Server) Set(change func(s *Server)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s)
}

// New is a Service of a directory of the test's, with nothing downloaded, and what
// stands behind it.
func New(t testing.TB) (*translation.Service, *Fake, *Server) {
	t.Helper()
	s := &Server{files: map[string][]byte{}, Asked: map[string]int{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		b, hold, fail := s.files[r.URL.Path], s.Hold, s.Fail
		s.Asked[r.URL.Path]++
		s.mu.Unlock()
		if fail || b == nil {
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
	c := catalog(func(name, content string) modelstore.File {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		_, _ = z.Write([]byte(content))
		_ = z.Close()
		sum := sha256.Sum256(b.Bytes())
		s.files["/"+name+".gz"] = b.Bytes()
		return modelstore.File{Name: name, URL: server.URL + "/" + name + ".gz", Size: int64(b.Len()), SHA256: hex.EncodeToString(sum[:])}
	})
	f := &Fake{}
	return translation.New(t.TempDir(), c, f.open), f, s
}

// Installed is a Service of dir with the translator f, where the languages of codes
// are there, and the sizes are those of real ones: for a test on a clock of its own,
// which no server keeps.
func Installed(t testing.TB, dir string, f *Fake, codes ...string) *translation.Service {
	t.Helper()
	c := catalog(func(name, content string) modelstore.File {
		sum := sha256.Sum256([]byte(name))
		file := modelstore.File{Name: name, URL: "https://localhost/" + name, SHA256: hex.EncodeToString(sum[:])}
		switch of := code(name); {
		case of == "core":
			file.Size = 25_400_000
		case strings.Contains(name, "_out"):
			file.Size = 7_400_000
		case strings.Contains(name, "_in"):
			file.Size = 7_000_000
		default:
			file.Size = 3_400_000
		}
		if of := code(name); slices.Contains(codes, of) || of == "core" && len(codes) > 0 {
			if err := os.WriteFile(filepath.Join(dir, file.Kept()), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return file
	})
	return translation.New(dir, c, f.open)
}
