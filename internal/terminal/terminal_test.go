// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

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

// Focus is told and kept from tview, and a paste keeps its lines however it
// ends them.
func TestScreenEvents(t *testing.T) {
	inner := tcell.NewSimulationScreen("")
	if err := inner.Init(); err != nil {
		t.Fatal(err)
	}
	defer inner.Fini()
	var told []bool
	s := OnScreen(inner, func(on bool) { told = append(told, on) })
	next := func(e tcell.Event) tcell.Event {
		if err := inner.PostEvent(e); err != nil {
			t.Fatal(err)
		}
		for {
			if e := s.PollEvent(); !isResize(e) {
				return e
			}
		}
	}
	line := func() *tcell.EventKey { return tcell.NewEventKey(tcell.KeyCtrlJ, 0, tcell.ModCtrl) }
	inner.PostEvent(tcell.NewEventFocus(false))
	inner.PostEvent(tcell.NewEventFocus(true))
	if e, ok := next(line()).(*tcell.EventKey); !ok || e.Key() != tcell.KeyCtrlJ {
		t.Errorf("Ctrl+J came as %v", e)
	}
	if !slices.Equal(told, []bool{false, true}) {
		t.Errorf("told of the focus %v", told)
	}
	altEnter := tcell.NewEventKey(tcell.KeyRune, 'm', tcell.ModAlt|tcell.ModCtrl)
	if e, ok := next(altEnter).(*tcell.EventKey); !ok || e.Key() != tcell.KeyEnter || e.Modifiers() != tcell.ModAlt {
		t.Errorf("Alt+Enter came as %v", e)
	}
	next(tcell.NewEventPaste(true))
	if e, ok := next(line()).(*tcell.EventKey); !ok || e.Key() != tcell.KeyEnter {
		t.Errorf("a pasted line feed came as %v", e)
	}
	next(tcell.NewEventPaste(false))
	if e, ok := next(line()).(*tcell.EventKey); !ok || e.Key() != tcell.KeyCtrlJ {
		t.Errorf("after the paste Ctrl+J came as %v", e)
	}
}

func isResize(e tcell.Event) bool { _, ok := e.(*tcell.EventResize); return ok }

// The C locale is UTF-8 on a terminal of today alone.
func TestCharset(t *testing.T) {
	for _, c := range []struct{ locale, term, want string }{
		{"C", "xterm-256color", "C.UTF-8"},
		{"POSIX", "tmux-256color", "C.UTF-8"},
		{"C", "vt220", "C"},
		{"ru_RU.KOI8-R", "xterm", "ru_RU.KOI8-R"},
	} {
		t.Setenv("LC_ALL", c.locale)
		t.Setenv("TERM", c.term)
		if useCharset(); os.Getenv("LC_ALL") != c.want {
			t.Errorf("%s on %s: %s, want %s", c.locale, c.term, os.Getenv("LC_ALL"), c.want)
		}
	}
	// What stands for a sign takes its room.
	for r, plain := range fallbacks {
		if Width(string(r)) != Width(plain) {
			t.Errorf("%c is %d wide, %q %d", r, Width(string(r)), plain, Width(plain))
		}
	}
}

// colorlessScreen is a screen in memory of a terminal of one color.
type colorlessScreen struct{ tcell.SimulationScreen }

func (colorlessScreen) Colors() int { return 0 }

func TestColorless(t *testing.T) {
	inner := colorlessScreen{tcell.NewSimulationScreen("")}
	if err := inner.Init(); err != nil {
		t.Fatal(err)
	}
	defer inner.Fini()
	s := OnScreen(inner, nil)
	photo := tcell.StyleDefault.Foreground(tcell.NewRGBColor(255, 255, 255)).Background(tcell.NewRGBColor(0, 0, 0))
	s.SetContent(0, 0, 'a', nil, tcell.StyleDefault.Foreground(tcell.ColorTeal).Bold(true))
	s.SetContent(1, 0, 'b', nil, photo)
	if _, _, got, _ := s.GetContent(0, 0); got != tcell.StyleDefault.Bold(true) {
		t.Errorf("a name is drawn %v", got)
	}
	if _, _, got, _ := s.GetContent(1, 0); got != photo {
		t.Errorf("a picture is drawn %v", got)
	}
}

func TestHasBraille(t *testing.T) {
	for _, c := range []struct {
		system, term string
		windows      bool
		want         bool
	}{
		{"linux", "xterm-256color", false, true}, {"linux", "tmux-256color", false, true}, {"linux", "linux", false, false},
		{"linux", "vt220", false, false}, {"windows", "", false, false}, {"windows", "", true, true},
	} {
		if got := hasBraille(c.system, c.term, c.windows); got != c.want {
			t.Errorf("%s %q: %v", c.system, c.term, got)
		}
	}
}

// The lines are where WrapAt says they are.
func TestWrapAt(t *testing.T) {
	const text = "  раз два  три\n\nчетыре-пять-шесть семь \nконец"
	for w := 1; w < 30; w++ {
		at := 0
		for i, row := range WrapAt(text, w) {
			if got := Wrap(text, w)[i]; got != text[row[0]:row[1]] || strings.Trim(text[at:row[0]], " \n") != "" {
				t.Fatalf("line %d at %d cells is %q, %q is left out before it", i, w, got, text[at:row[0]])
			}
			at = row[1]
		}
		if strings.Trim(text[at:], " \n") != "" {
			t.Fatalf("%q is left out at %d cells", text[at:], w)
		}
	}
}

// A frame asked for after the terminal was closed ends: tcell would draw it for
// ever.
func TestNoFrameAfterTheEnd(t *testing.T) {
	ti, err := tcell.LookupTerminfo("xterm-256color")
	if err != nil {
		t.Fatal(err)
	}
	inner, err := tcell.NewTerminfoScreenFromTtyTerminfo(&device{done: make(chan struct{})}, ti)
	if err != nil {
		t.Fatal(err)
	}
	if err := inner.Init(); err != nil {
		t.Fatal(err)
	}
	s := OnScreen(inner, func(bool) {})
	s.Show()
	s.Fini()
	done := make(chan bool)
	go func() {
		s.Show()
		s.Sync()
		s.Fini()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("it is drawn for ever")
	}
}

// A path that comes at once is a paste, however it is written, and what comes
// by the key, or after it, is as it was.
func TestTypedPathIsPasted(t *testing.T) {
	inner := tcell.NewSimulationScreen("")
	if err := inner.Init(); err != nil {
		t.Fatal(err)
	}
	defer inner.Fini()
	s := OnScreen(inner, func(bool) {})
	poll := func() string {
		for {
			switch e := s.PollEvent().(type) {
			case *tcell.EventPaste:
				return map[bool]string{true: "<", false: ">"}[e.Start()]
			case *tcell.EventKey:
				if e.Key() == tcell.KeyRune {
					return string(e.Rune())
				}
				return e.Name()
			}
		}
	}
	for _, c := range []struct{ typed, want string }{
		{"/a/b", "</a/b>"}, {"'/a b' ", "<'/a b' >"}, {"/ab", "/ab"}, {"abcde", "abcde"},
	} {
		for _, r := range c.typed {
			inner.PostEvent(tcell.NewEventKey(tcell.KeyRune, r, 0))
		}
		inner.PostEvent(tcell.NewEventKey(tcell.KeyF5, 0, 0))
		got := ""
		for k := poll(); k != "F5"; k = poll() {
			got += k
		}
		if got != c.want {
			t.Errorf("%q came as %q, want %q", c.typed, got, c.want)
		}
	}
	inner.PostEvent(tcell.NewEventKey(tcell.KeyRune, '/', 0))
	if got := poll(); got != "/" {
		t.Errorf("a slash alone came as %q", got)
	}
	if beginsPath(tcell.NewEventKey(tcell.KeyRune, 'C', 0), "linux") || !beginsPath(tcell.NewEventKey(tcell.KeyRune, 'C', 0), "windows") {
		t.Error("a drive is one of Windows alone")
	}
}
