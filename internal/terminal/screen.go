// SPDX-License-Identifier: Unlicense OR MIT

// Package terminal opens the screen the client in a terminal (cmd/cli) draws
// on, a tcell one, on the terminals of today and on old ones, and prepares
// text for it: what others wrote is cleaned of what a terminal would act on.
package terminal

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/gdamore/tcell/v2/encoding"
	xencoding "golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
)

// Screen is the terminal's screen. It tells whether the terminal has the
// keyboard, which tview does not ask for.
type Screen struct {
	tcell.Screen
	focused func(bool)
	pasting bool
	// colorless is a terminal of one color.
	colorless bool
}

// Open takes over the terminal. focused is called, from a goroutine of the
// screen's reader, as the terminal gets the keyboard and loses it, where it
// tells. Fini gives the terminal back.
func Open(focused func(bool)) (*Screen, error) {
	useCharset()
	// The character sets of the locales before UTF-8.
	encoding.Register()
	for name, charset := range cyrillic {
		tcell.RegisterEncoding(name, charset)
	}
	inner, err := newScreen()
	if err == nil {
		err = inner.Init()
	}
	if err != nil {
		return nil, fmt.Errorf("terminal %q: %w", os.Getenv("TERM"), err)
	}
	s := OnScreen(inner, focused)
	s.EnableFocus()
	return s, nil
}

// newScreen is tcell's screen, without the pauses the descriptions of the
// first terminals ask for after each move of the cursor: what goes by their
// names today is a program, which needs none, and a frame took seconds.
func newScreen() (tcell.Screen, error) {
	if runtime.GOOS != "windows" {
		if ti, err := tcell.LookupTerminfo(os.Getenv("TERM")); err == nil && ti.PadChar != "" {
			unpadded := *ti
			unpadded.PadChar = ""
			return tcell.NewTerminfoScreenFromTtyTerminfo(nil, &unpadded)
		}
	}
	return tcell.NewScreen()
}

// cyrillic are the character sets of Cyrillic tcell leaves out.
var cyrillic = map[string]xencoding.Encoding{
	"CP1251": charmap.Windows1251, "windows-1251": charmap.Windows1251,
	"CP866": charmap.CodePage866, "IBM866": charmap.CodePage866,
}

// OnScreen is Screen on one that is ready, such as a test's.
func OnScreen(inner tcell.Screen, focused func(bool)) *Screen {
	for r, plain := range fallbacks {
		inner.RegisterRuneFallback(r, plain)
	}
	return &Screen{Screen: inner, focused: focused, colorless: inner.Colors() < 8}
}

// Init does nothing: the screen is ready since Open, which told what failed.
// tview calls it, and drops its error.
func (s *Screen) Init() error { return nil }

// SetContent draws a cell. A terminal without colors has none of the
// palette's: tcell turns what has one in reverse, and names and lines came
// white all over. A picture's, which are RGB, it needs for that.
func (s *Screen) SetContent(x, y int, primary rune, combining []rune, style tcell.Style) {
	if s.colorless {
		if fg, _, _ := style.Decompose(); !fg.IsRGB() {
			style = style.Foreground(tcell.ColorDefault)
		}
	}
	s.Screen.SetContent(x, y, primary, combining, style)
}

// PollEvent is the next event but for those of the focus, which it tells. A
// line feed among what is pasted is a new line, as a carriage return is:
// tview would leave it out.
func (s *Screen) PollEvent() tcell.Event {
	for {
		e := s.Screen.PollEvent()
		switch e := e.(type) {
		case *tcell.EventFocus:
			s.focused(e.Focused)
			continue
		case *tcell.EventPaste:
			s.pasting = e.Start()
		case *tcell.EventKey:
			if s.pasting && e.Key() == tcell.KeyCtrlJ {
				return tcell.NewEventKey(tcell.KeyEnter, '\r', tcell.ModNone)
			}
			if e.Key() == tcell.KeyRune && e.Rune() == 'm' && e.Modifiers() == tcell.ModAlt|tcell.ModCtrl {
				// Alt+Enter of a terminal without the newer key sequences:
				// tcell takes its carriage return for Ctrl+M.
				return tcell.NewEventKey(tcell.KeyEnter, '\r', tcell.ModAlt)
			}
		}
		return e
	}
}

// CellAspect is the width of a cell by its height: half, where the terminal
// does not tell its size in pixels.
func (s *Screen) CellAspect() float64 {
	if tty, ok := s.Tty(); ok {
		if size, err := tty.WindowSize(); err == nil && size.Width > 0 && size.Height > 0 {
			if w, h := size.CellDimensions(); w > 0 && h > 0 {
				// A terminal that tells nonsense draws no pencils.
				return min(max(float64(w)/float64(h), 0.25), 1)
			}
		}
	}
	return 0.5
}

// fallbacks take the place of the client's own signs on a terminal whose
// character set lacks them, beside tcell's for lines and arrows. Each is as
// wide as the sign.
var fallbacks = map[rune]string{
	'▌': ">", '…': "~", '–': "-", '—': "-", '·': "*", '✓': "v", '✗': "x",
	// What pictures are drawn with.
	'▁': "_", '▂': "_", '▃': "_", '▄': "_", '▅': "=", '▆': "=", '▇': "#", '█': "#",
	'▉': "#", '▊': "#", '▋': "#", '▍': "|", '▎': "|", '▏': "|", '▐': "|",
	'▖': ",", '▗': ".", '▘': "'", '▝': "'", '▚': "\\", '░': ".", '▒': "+", '▓': "%",
	'●': "*", '○': "o", '⭐': "* ", '«': "\"", '»': "\"", '↑': "^", '↓': "v",
}

// unicodeTerminals start the names of the terminals that show UTF-8 whatever
// the locale is.
var unicodeTerminals = []string{"xterm", "screen", "tmux", "rxvt-unicode", "alacritty", "kitty", "foot", "konsole", "vte", "gnome", "wezterm", "ghostty", "st-"}

// useCharset has the C locale, which containers and servers often have, mean
// UTF-8 on a terminal of today: ASCII would leave a question mark of each
// letter that is not Latin. An old terminal, and any other locale, is taken
// at its word.
func useCharset() {
	locale := ""
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if locale = os.Getenv(name); locale != "" {
			break
		}
	}
	if locale != "C" && locale != "POSIX" {
		return
	}
	term := os.Getenv("TERM")
	for _, name := range unicodeTerminals {
		if strings.HasPrefix(term, name) {
			os.Setenv("LC_ALL", "C.UTF-8")
			return
		}
	}
}
