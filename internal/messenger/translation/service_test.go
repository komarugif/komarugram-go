// SPDX-License-Identifier: Unlicense OR MIT

package translation_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"komarugram/internal/messenger/langnames"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/translation"
	"komarugram/internal/messenger/translation/translationtest"
)

// The catalog built in has every language whole, at a commit, and most of those
// Telegram translates into.
func TestBuiltinCatalog(t *testing.T) {
	c := translation.Builtin()
	files := 0
	for _, f := range append([]translation.Language{{Code: "core", Words: c.Core, In: c.Core, Out: c.Core}}, c.Languages...) {
		for _, f := range []struct {
			name, url, sum string
			size           int64
		}{{f.Words.Name, f.Words.URL, f.Words.SHA256, f.Words.Size}, {f.In.Name, f.In.URL, f.In.SHA256, f.In.Size}, {f.Out.Name, f.Out.URL, f.Out.SHA256, f.Out.Size}} {
			files++
			if !strings.HasPrefix(f.url, "https://raw.githubusercontent.com/") || strings.Contains(f.url, "/main/") || !strings.HasSuffix(f.url, "/"+f.name+".gz") || f.size < 1<<20 || len(f.sum) != 64 {
				t.Errorf("file %+v", f)
			}
		}
	}
	known := 0
	for _, code := range langnames.Targets {
		if _, ok := c.Language(code); ok {
			known++
		}
	}
	if files < 200 || known < 70 {
		t.Errorf("%d files, %d of Telegram's languages", files, known)
	}
}

func download(t *testing.T, s *translation.Service, codes ...string) {
	t.Helper()
	changed := make(chan struct{}, 1)
	defer s.Watch(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})()
	for _, code := range codes {
		s.Download(code)
	}
	for {
		active := false
		for code, d := range s.Downloads() {
			if d.Err != nil {
				t.Fatalf("%s: %v", code, d.Err)
			}
			active = active || d.Active
		}
		if !active {
			return
		}
		<-changed
	}
}

// Languages come with what all of them need, once for two at the same time, and it
// goes with the last.
func TestDownload(t *testing.T) {
	s, _, server := translationtest.New(t)
	both, one := s.DownloadSize("en", "ru"), s.DownloadSize("en")
	if core := s.Catalog().Core.Size; both >= 2*one || both <= one || one <= core {
		t.Errorf("one language is %d, two are %d, what all need %d", one, both, core)
	}
	if missing, ok := s.Missing("en", "ru", "en"); !ok || !slices.Equal(missing, []string{"en", "ru"}) {
		t.Errorf("missing %v", missing)
	}
	if _, ok := s.Missing("en", "eo"); ok {
		t.Error("a language of no catalog is known")
	}
	download(t, s, "en", "ru")
	server.Set(func(server *translationtest.Server) {
		for path, n := range server.Asked {
			if n != 1 {
				t.Errorf("%s was downloaded %d times", path, n)
			}
		}
	})
	if got := s.Installed(); !slices.Equal(got, []string{"en", "ru"}) || s.DownloadSize("pl") >= one {
		t.Errorf("installed %v, another is %d", got, s.DownloadSize("pl"))
	}
	if err := s.Remove("en"); err != nil || !s.State("ru").Installed || s.State("en").Installed {
		t.Fatalf("one of two removed: %v", err)
	}
	if err := s.Remove("ru"); err != nil || s.DownloadSize("en", "ru") != both {
		t.Fatalf("something is left of the last (%v)", err)
	}
}

// A download that fails says why until it is tried again; one cancelled does not.
func TestDownloadFails(t *testing.T) {
	s, _, server := translationtest.New(t)
	server.Set(func(s *translationtest.Server) { s.Fail = true })
	changed := make(chan struct{}, 64)
	defer s.Watch(func() { changed <- struct{}{} })()
	s.Download("en")
	for s.Downloads()["en"].Active {
		<-changed
	}
	if s.Downloads()["en"].Err == nil || s.State("en").Installed {
		t.Fatalf("after a refusal: %+v", s.Downloads())
	}
	server.Set(func(s *translationtest.Server) { s.Fail, s.Hold = false, make(chan struct{}) })
	s.Download("en")
	s.Cancel("en")
	for s.Downloads()["en"].Active {
		<-changed
	}
	if len(s.Downloads()) != 0 || s.State("en").Installed {
		t.Fatalf("after it was cancelled: %+v", s.Downloads())
	}
}

// A text keeps its lines and its formatting, what was translated is not again,
// unless it is private, and what comes is told on the way.
func TestTranslate(t *testing.T) {
	f := &translationtest.Fake{Answers: map[string]string{"<b>Good</b> news": "Хорошие <b>новости</b>", "See you": "До встречи"}}
	s := translationtest.Installed(t, t.TempDir(), f, "en", "ru")
	text := translation.Text{From: "en", Into: "ru", Text: "Good news\n\nhttps://t.me\nSee you", Entities: []model.Entity{{Kind: "bold", Length: 4}, {Kind: "url", Offset: 11, Length: 12}}}
	var told []string
	got, err := s.Translate(t.Context(), text, func(c translation.Coming) {
		told = append(told, c.Text)
		if before := []string{"Хорошие", "Хорошие новости\n\nhttps://t.me\nДо "}[len(told)-1]; c.Left != len([]rune(before)) || !strings.HasPrefix(c.Text, before) {
			t.Errorf("%d units of %q are translated", c.Left, c.Text)
		}
		for _, e := range c.Entities {
			if e.Kind == "url" && string([]rune(c.Text)[e.Offset:e.Offset+e.Length]) != "https://t.me" {
				t.Errorf("the link is at %+v of %q", e, c.Text)
			}
		}
	})
	want := "Хорошие новости\n\nhttps://t.me\nДо встречи"
	if err != nil || got.Text != want || len(got.Entities) != 2 || got.Entities[0] != (model.Entity{Kind: "bold", Offset: 8, Length: 7}) || got.Entities[1].Offset != 17 {
		t.Fatalf("%q with %+v (%v)", got.Text, got.Entities, err)
	}
	if !slices.Equal(told, []string{"Хорошие\n\nhttps://t.me\nSee you", "Хорошие новости\n\nhttps://t.me\nДо you"}) {
		t.Errorf("told %q", told)
	}
	asked := func() (n int) { f.Set(func(f *translationtest.Fake) { n = len(f.Asked) }); return n }
	if _, err := s.Translate(t.Context(), text, nil); err != nil || asked() != 2 {
		t.Errorf("the same text again: the model was asked %d times (%v)", asked(), err)
	}
	text.Text, text.Entities, text.Private = "Secret", nil, true
	for range 2 {
		if _, err := s.Translate(t.Context(), text, nil); err != nil {
			t.Fatal(err)
		}
	}
	if asked() != 4 {
		t.Errorf("a private text was kept: the model was asked %d times", asked())
	}
	if _, err := s.Translate(t.Context(), translation.Text{From: "pl", Into: "ru", Text: "x"}, nil); !errors.Is(err, translation.ErrNoLanguage) {
		t.Errorf("from a language that is not there: %v", err)
	}
}

// Two pairs of languages stay loaded. A translator that failed is opened anew, and
// one nobody asks for is let go.
func TestTranslatorLife(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		f := &translationtest.Fake{}
		s := translationtest.Installed(t, dir, f, "en", "ru", "pl", "de")
		n := 0
		translate := func(from string) error {
			n++
			_, err := s.Translate(t.Context(), translation.Text{From: from, Into: "ru", Text: strings.Repeat("word ", n)}, nil)
			return err
		}
		for _, from := range []string{"en", "pl", "en", "de", "en", "pl"} {
			if err := translate(from); err != nil {
				t.Fatal(err)
			}
		}
		broken := errors.New("broken")
		f.Set(func(f *translationtest.Fake) {
			if want := []string{"en-ru", "pl-ru", "de-ru", "pl-ru"}; !slices.Equal(f.Loaded, want) || f.Opened != 1 {
				t.Errorf("loaded %v in %d translators", f.Loaded, f.Opened)
			}
			f.Err = broken
		})
		if err := translate("en"); !errors.Is(err, broken) {
			t.Fatal(err)
		}
		f.Set(func(f *translationtest.Fake) { f.Err = nil })
		if err := translate("en"); err != nil {
			t.Fatal(err)
		}
		// One given up is not a failure.
		ctx, cancel := context.WithCancel(t.Context())
		f.Set(func(f *translationtest.Fake) { f.Gate = make(chan struct{}) })
		done := make(chan error)
		go func() {
			_, err := s.Translate(ctx, translation.Text{From: "en", Into: "ru", Text: "given up"}, nil)
			done <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		f.Set(func(f *translationtest.Fake) {
			if f.Opened != 2 || f.Closed != 1 {
				t.Errorf("opened %d, closed %d", f.Opened, f.Closed)
			}
		})
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		f.Set(func(f *translationtest.Fake) {
			if f.Closed != 2 {
				t.Error("the translator stays with nothing to do")
			}
		})
	})
}
