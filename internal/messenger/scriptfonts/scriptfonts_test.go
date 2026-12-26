// SPDX-License-Identifier: Unlicense OR MIT

package scriptfonts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-text/typesetting/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"

	"komarugram/internal/testenv"
)

func TestRunes(t *testing.T) {
	set := Runes{{'a', 'f'}, {'x', 'x'}, {0x20000, 0x2A6DF}}
	data, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	var back Runes
	if err := json.Unmarshal(data, &back); err != nil || !slices.Equal(back, set) {
		t.Errorf("read back %v, %v", back, err)
	}
	for r, want := range map[rune]bool{'a': true, 'f': true, 'g': false, 'x': true, 'y': false, 0x2A6DF: true, 0x2A6E0: false} {
		if set.Contains(r) != want {
			t.Errorf("Contains(%U) is %v", r, !want)
		}
	}
	for _, c := range []struct{ without, want Runes }{
		{nil, set},
		{Runes{{'c', 'd'}}, Runes{{'a', 'b'}, {'e', 'f'}, {'x', 'x'}, {0x20000, 0x2A6DF}}},
		{Runes{{0, 'b'}, {'e', 0x20000}}, Runes{{'c', 'd'}, {0x20001, 0x2A6DF}}},
		{Runes{{0, 0x10FFFF}}, nil},
	} {
		if got := set.Without(c.without); !slices.Equal(got, c.want) {
			t.Errorf("without %v: %v, want %v", c.without, got, c.want)
		}
	}
	// "gA==" is a varint cut off.
	if err := json.Unmarshal([]byte(`"gA=="`), &back); err == nil {
		t.Error("broken ranges were read")
	}
}

func TestCatalog(t *testing.T) {
	ids := map[string]bool{}
	for _, f := range Catalog() {
		if ids[f.ID] || f.Family == "" || f.Size <= 0 || len(f.SHA256) != 64 || len(f.Runes) == 0 || !strings.HasPrefix(f.URL, "https://raw.githubusercontent.com/notofonts/") {
			t.Errorf("font %s of the catalog: %q, %d bytes, %s", f.ID, f.Family, f.Size, f.URL)
		}
		ids[f.ID] = true
	}
}

// TestPick checks which font of the catalog a character asks for.
func TestPick(t *testing.T) {
	fonts := Catalog()
	all := func(int) bool { return true }
	for _, c := range []struct {
		text, languages, held, want string
	}{
		{text: "ạ", want: "NotoSans"},
		{text: "مرحبا", want: "NotoSansArabic"},
		// The letters of a script are its font's, though another has them.
		{text: "مرحبا", held: "NotoSansMath", want: "NotoSansArabic"},
		{text: "ก", want: "NotoSansThai"},
		{text: "☭", want: "NotoSansSymbols"},
		{text: "𝓐", want: "NotoSansMath"},
		{text: "★", want: "NotoSansSymbols2"},
		// A font here is used before another is fetched.
		{text: "★", held: "NotoSansSC", want: "NotoSansSC"},
		{text: "★", languages: "ja", want: "NotoSansSymbols2"},
		{text: "।", held: "NotoSansBengali", want: "NotoSansBengali"},
		{text: "漢字", want: "NotoSansSC"},
		{text: "「漢字」", want: "NotoSansSC"},
		{text: "日本の", want: "NotoSansJP"},
		{text: "漢字 한글", want: "NotoSansKR"},
		{text: "한글", want: "NotoSansKR"},
		{text: "漢字", languages: "ru en-US ja-JP", want: "NotoSansJP"},
		{text: "漢字", languages: "zh-TW", want: "NotoSansTC"},
		{text: "漢字", languages: "zh-Hant-HK", want: "NotoSansTC"},
		{text: "漢字", languages: "zh-CN", want: "NotoSansSC"},
		{text: "漢字", languages: "ja", held: "NotoSansSC", want: "NotoSansJP"},
		// What the preferred font lacks.
		{text: "汉", languages: "ja", held: "NotoSansJP", want: "NotoSansSC"},
		// The client's own fonts, emoji, nothing.
		{text: "a"}, {text: "ж"}, {text: "→"}, {text: "😀"}, {text: "\u200d"}, {text: "\u0378"}, {text: "\ue000"},
	} {
		held := func(i int) bool { return fonts[i].ID == c.held }
		text := []rune(c.text)
		got := ""
		if i := pick(fonts, preferred(fonts, strings.Fields(c.languages)), text[0], text, all, held); i >= 0 {
			got = fonts[i].ID
		}
		if got != c.want {
			t.Errorf("%q for %q with %q here: %q, want %q", c.text, c.languages, c.held, got, c.want)
		}
	}
}

// server serves two fonts, for Ж and for Ю, and counts the requests.
type server struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	asked  []string
}

func (s *server) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

func (s *server) answer(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
}

func newServer(t *testing.T) (*server, []Font) {
	testenv.Waits(t, "downloads of fonts")
	files := map[string][]byte{"/zhe.ttf": goregular.TTF, "/yu.ttf": gomono.TTF}
	s := &server{status: http.StatusOK}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.asked = append(s.asked, r.URL.Path)
		status := s.status
		s.mu.Unlock()
		w.WriteHeader(status)
		if status == http.StatusOK {
			w.Write(files[r.URL.Path])
		}
	}))
	t.Cleanup(s.Close)
	entry := func(id, path string, r rune) Font {
		sum := sha256.Sum256(files[path])
		return Font{ID: id, Family: id, URL: s.URL + path, Size: int64(len(files[path])), SHA256: hex.EncodeToString(sum[:]), Runes: Runes{{r, r}}}
	}
	return s, []Font{entry("zhe", "/zhe.ttf", 'Ж'), entry("yu", "/yu.ttf", 'Ю')}
}

func wait(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no %s", what)
		}
	}
}

func (l *Loader) note(text string) {
	for runes := []rune(text); len(runes) > 0; runes = runes[1:] {
		l.Note(runes)
	}
}

// recorded waits until a client started anew has the fonts of l, the last
// thing written.
func recorded(t *testing.T, l *Loader) {
	t.Helper()
	wait(t, "record of the fonts", func() bool {
		next := New(l.fonts, l.dir, func() {})
		next.Preload()
		return next.Key() == l.Key()
	})
}

// TestFontsAreFetchedOnce checks that a text fetches the fonts it needs and
// no other, once, and that the next run has them from the disk.
func TestFontsAreFetchedOnce(t *testing.T) {
	s, fonts := newServer(t)
	dir := t.TempDir()
	changed := make(chan struct{}, 8)
	l := New(fonts, dir, func() { changed <- struct{}{} })
	l.note("abc ДЯ")
	if l.Key() != "" || len(l.Faces()) != 0 {
		t.Error("fonts before any is needed")
	}
	l.note("ЖЖ")
	wait(t, "font", func() bool { return len(changed) == 1 })
	if got := s.requests(); !slices.Equal(got, []string{"/zhe.ttf"}) {
		t.Errorf("requests %q", got)
	}
	faces := l.Faces()
	if len(faces) != 1 {
		t.Fatalf("%d faces", len(faces))
	}
	// The shaper takes it for its own characters only.
	cmap := faces[0].Face.Face().Cmap
	if got := cmap.(font.CmapRuneRanger).RuneRanges(nil); !slices.Equal(got, [][2]rune{{'Ж', 'Ж'}}) {
		t.Errorf("the face is for %v", got)
	}
	if _, ok := cmap.Lookup(' '); !ok {
		t.Error("the face shapes no spaces")
	}
	recorded(t, l)
	if got := s.requests(); len(got) != 1 {
		t.Errorf("requests for a font on the disk: %q", got)
	}
}

// TestFailedDownloadWaits checks that a download that failed is not
// repeated by the text that needs it, only later or once the network is
// back.
func TestFailedDownloadWaits(t *testing.T) {
	s, fonts := newServer(t)
	s.answer(http.StatusBadGateway)
	changed := make(chan struct{}, 8)
	l := New(fonts, t.TempDir(), func() { changed <- struct{}{} })
	l.note("Ж")
	wait(t, "failure", func() bool { return !l.retryTime().IsZero() })
	l.note("ЖЮ")
	time.Sleep(200 * time.Millisecond)
	if got := s.requests(); len(got) != 1 {
		t.Errorf("requests while downloads fail: %q", got)
	}
	s.answer(http.StatusOK)
	l.Retry()
	wait(t, "fonts", func() bool { return len(l.Faces()) == 2 })
	recorded(t, l)
	if got := s.requests(); len(got) != 3 {
		t.Errorf("requests: %q", got)
	}
}

// TestRefusedFontIsNotAskedAgain checks a server without the relay, and a
// file that is not the one of the catalog.
func TestRefusedFontIsNotAskedAgain(t *testing.T) {
	s, fonts := newServer(t)
	refusals := func(l *Loader) (n int) {
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, st := range l.states {
			if st == refused {
				n++
			}
		}
		return n
	}
	fonts[0].SHA256 = strings.Repeat("0", 64)
	l := New(fonts, t.TempDir(), func() { t.Error("a font was taken") })
	l.note("Ж")
	wait(t, "refusal of another file", func() bool { return refusals(l) == 1 })
	s.answer(http.StatusNotFound)
	l.note("Ю")
	wait(t, "refusal", func() bool { return refusals(l) == 2 })
	l.note("ЖЮ")
	l.Retry()
	time.Sleep(200 * time.Millisecond)
	if got := s.requests(); len(got) != 2 {
		t.Errorf("requests: %q", got)
	}
}
