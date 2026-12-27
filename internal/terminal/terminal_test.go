// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDecoder(t *testing.T) {
	for in, want := range map[string][]Key{
		"aя":                            {{Rune: 'a'}, {Rune: 'я'}},
		"\r\n":                          {{Code: Enter}, {Rune: 'j', Ctrl: true}},
		"\x0f\x7f\t":                    {{Rune: 'o', Ctrl: true}, {Code: Backspace}, {Code: Tab}},
		"\x1b[A\x1bOB":                  {{Code: Up}, {Code: Down}},
		"\x1b[1;5C":                     {{Code: Right, Ctrl: true}},
		"\x1b[5~\x1b[3~":                {{Code: PageUp}, {Code: Delete}},
		"\x1b\r\x1bb":                   {{Code: Enter, Alt: true}, {Rune: 'b', Alt: true}},
		"\x1b[?1;2cx":                   {{Rune: 'x'}},
		"\x1b[I\x1b[O":                  {{Code: FocusIn}, {Code: FocusOut}},
		"\x1bOP\x1b[15~":                {{Code: Function, Rune: 1}, {Code: Function, Rune: 5}},
		"\xff\xc2\x9bb":                 {{Rune: 'b'}},
		"\x1b[200~a\rb\x1b[A\x1b[201~c": {{Code: Paste, Text: "a\nb\x1b[A"}, {Rune: 'c'}},
	} {
		var whole Decoder
		if got := whole.Feed([]byte(in)); !slices.Equal(got, want) {
			t.Errorf("%q: %+v, want %+v", in, got, want)
		}
		// The same byte by byte, as a slow connection brings it.
		var slow Decoder
		var got []Key
		for i := range len(in) {
			got = append(got, slow.Feed([]byte{in[i]})...)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q byte by byte: %+v, want %+v", in, got, want)
		}
	}
}

// Escape alone is a key once nothing follows it.
func TestLoneEscape(t *testing.T) {
	r, w := io.Pipe()
	keys, done := make(chan Key), make(chan struct{})
	defer close(done)
	go readKeys(r, keys, done)
	io.WriteString(w, "\x1b")
	select {
	case k := <-keys:
		if k.Code != Escape {
			t.Errorf("got %+v", k)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no key")
	}
	w.Close()
	if _, ok := <-keys; ok {
		t.Error("a key after the terminal was gone")
	}
}

// What others write cannot drive the terminal.
func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b]0;title\x07hi\x1b[2J": "]0;titlehi[2J",
		"a\u009b31mb":               "a31mb",
		"a\u202egpj.exe":            "agpj.exe",
		"1\t2\r\n3":                 "1    2\n3",
	} {
		if got := Clean(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := CleanLine(" a\n b\x00 "); got != "a b" {
		t.Errorf("one line: %q", got)
	}
}

func TestWidth(t *testing.T) {
	for s, want := range map[string]int{
		"abc": 3, "привет": 6, "日本": 4, "e\u0301": 1, "👋": 2, "👍🏽": 2,
		"👨\u200d👩\u200d👧": 2, "🇺🇦🇵🇱": 4, "": 0,
	} {
		if got := Width(s); got != want {
			t.Errorf("%q: %d, want %d", s, got, want)
		}
	}
}

func TestWrap(t *testing.T) {
	for _, c := range []struct {
		s    string
		w    int
		want []string
	}{
		{"one two three", 8, []string{"one two", "three"}},
		{"one\n\ntwo", 8, []string{"one", "", "two"}},
		{"abcdefgh ij", 4, []string{"abcd", "efgh", "ij"}},
		{"日本語", 5, []string{"日本", "語"}},
		{"", 5, []string{""}},
		{"日", 1, []string{"日"}},
	} {
		if got := Wrap(c.s, c.w); !slices.Equal(got, c.want) {
			t.Errorf("%q in %d: %q, want %q", c.s, c.w, got, c.want)
		}
	}
	if got := Cut("привет", 4); got != "при…" {
		t.Errorf("cut: %q", got)
	}
}

// Only the rows that changed are written again.
func TestScreen(t *testing.T) {
	var out strings.Builder
	s := NewScreen(&out)
	frame := func(second string) *Frame {
		f := NewFrame(20, 2)
		f.Put(0, 0, 10, Text("first", Style{}), Style{})
		f.Put(10, 0, 10, Text("beside", Style{Bold: true}), Style{})
		f.Put(0, 1, 6, Text(second, Style{}), Style{})
		return f
	}
	f := frame("second")
	if got := f.String(); got != "first     beside\nsecond" {
		t.Errorf("frame: %q", got)
	}
	s.Draw(f)
	out.Reset()
	s.Draw(frame("a longer one"))
	if got := out.String(); strings.Contains(got, "first") || !strings.Contains(got, "a lon…") {
		t.Errorf("drew %q", got)
	}
}
