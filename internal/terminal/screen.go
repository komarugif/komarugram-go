// SPDX-License-Identifier: Unlicense OR MIT

// Package terminal opens the screen the client in a terminal (cmd/cli) draws
// on, a tcell one, on the terminals of today and on old ones, and prepares
// text for it: what others wrote is cleaned of what a terminal would act on.
package terminal

import (
	"fmt"
	"image"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"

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
	// ahead are the events to give next, and after the one read past them, nil
	// for none (typedPath).
	ahead []tcell.Event
	after tcell.Event
	// colorless is a terminal of one color, and braille one that likely has
	// the characters of Braille.
	colorless, braille bool
	// graphics are the pictures in pixels, nil where the terminal is not
	// asked for them; shownAt is the size of the last frame.
	graphics *graphics
	shownAt  image.Point
	// ended is set once the terminal was given back, by the user or as it was
	// closed: a frame that comes after, as a step of what moves does, is not for
	// tcell, which draws it for ever, with a lock held that no signal gets past.
	// ending guards it.
	ending sync.Mutex
	ended  bool
}

// Open takes over the terminal. focused is called, from a goroutine of the
// screen's reader, as the terminal gets the keyboard and loses it, where it
// tells; changed, as the frame is to be drawn again, from any. Fini gives the
// terminal back.
func Open(focused func(bool), changed func()) (*Screen, error) {
	useCharset()
	// The character sets of the locales before UTF-8.
	encoding.Register()
	for name, charset := range cyrillic {
		tcell.RegisterEncoding(name, charset)
	}
	var pictures *graphics
	if runtime.GOOS != "windows" {
		pictures = newGraphics(nil, changed)
		if hasModernName(term()) {
			pictures.usual = 256
		}
	}
	inner, err := newScreen(pictures)
	if err == nil {
		err = inner.Init()
	}
	if err != nil {
		return nil, fmt.Errorf("terminal %q: %w", term(), err)
	}
	s := OnScreen(inner, focused)
	s.braille = inner.CanDisplay('⣿', false) && hasBraille(runtime.GOOS, term(), os.Getenv("WT_SESSION") != "")
	s.EnableFocus()
	if pictures != nil {
		s.graphics = pictures
		// The answer to the attributes comes after that of the protocol, which
		// goes before sixels.
		asked := askAttributes
		if asksGraphics(term()) {
			asked = question + asked
		}
		io.WriteString(pictures.out, asked)
	}
	return s, nil
}

// newScreen is tcell's screen, without the pauses the descriptions of the
// first terminals ask for after each move of the cursor: what goes by their
// names today is a program, which needs none, and a frame took seconds.
// pictures, unless nil, go by its device.
func newScreen(pictures *graphics) (tcell.Screen, error) {
	if runtime.GOOS == "windows" {
		return tcell.NewScreen()
	}
	ti, err := tcell.LookupTerminfo(term())
	if err != nil {
		return nil, err
	}
	unpadded := *ti
	unpadded.PadChar = ""
	device, err := tcell.NewDevTty()
	if err != nil {
		return nil, err
	}
	if pictures != nil {
		listened := &tty{Tty: device, heard: pictures.hear}
		pictures.out, device = listened, listened
	}
	return tcell.NewTerminfoScreenFromTtyTerminfo(device, &unpadded)
}

// hasBraille reports whether the font of a terminal is likely to have Braille,
// which none tells: that of the system's console has not, nor that of Windows'
// old one, which windowsTerminal is not.
func hasBraille(system, term string, windowsTerminal bool) bool {
	if system == "windows" {
		return windowsTerminal
	}
	return hasModernName(term)
}

// hasModernName reports whether the terminal named term is one of today.
func hasModernName(term string) bool {
	return slices.ContainsFunc(unicodeTerminals, func(name string) bool { return strings.HasPrefix(term, name) })
}

// Braille reports whether the characters of Braille are likely to show.
func (s *Screen) Braille() bool { return s.braille }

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
	if s.graphics != nil {
		// Whatever is drawn covers the picture there was; a picture's cell is
		// empty under it.
		picture, ok := graphicCell(primary, combining, style)
		if !ok && primary == graphicRune {
			// One written again in another color is of the picture that is
			// there; and of none when it is not that cell of it.
			if there := s.graphics.owner(x, y); there.id != 0 && len(combining) == 2 && there.cell == image.Pt(int(combining[1]-digits), int(combining[0]-digits)) {
				picture, ok = there, true
			} else {
				primary, combining = ' ', nil
			}
		}
		if s.graphics.own(x, y, picture); ok {
			// Konsole paints anew the cells that changed, and does not count
			// a picture that came or moved over them: the color of the text
			// there is not, another in each row of each picture and, in the
			// first cell of a row, in each frame of one that moves, tells it.
			turns := 0
			if picture.cell.X == 0 && s.graphics.moving(picture.id) != nil {
				turns = s.graphics.turns
			}
			hue := 16 + (int(picture.id)*31+picture.cell.Y+7*turns)%216
			_, _, attrs := style.Decompose()
			primary, combining, style = ' ', nil, tcell.StyleDefault.Foreground(tcell.PaletteColor(hue))
			if attrs&tcell.AttrReverse != 0 {
				// In a row in reverse the color would show: what is not seen of
				// an empty cell tells it there.
				mark := int(picture.id) + turns
				style = tcell.StyleDefault.Reverse(true).Bold(mark&1 != 0).Italic(mark&2 != 0)
			}
			if r, under, ok := s.graphics.beneath(picture); ok {
				primary, combining, style = r[0], r[1:], under
			}
		}
	}
	if s.colorless {
		if fg, _, _ := style.Decompose(); !fg.IsRGB() {
			style = style.Foreground(tcell.ColorDefault)
		}
	}
	s.Screen.SetContent(x, y, primary, combining, style)
}

// GetContent is what SetContent was given, for a cell of a picture too: tview's
// table reads its cells and writes them again in other colors.
func (s *Screen) GetContent(x, y int) (primary rune, combining []rune, style tcell.Style, width int) {
	primary, combining, style, width = s.Screen.GetContent(x, y)
	if s.graphics == nil {
		return primary, combining, style, width
	}
	if o := s.graphics.owner(x, y); o.id != 0 {
		text, fg := (&Graphic{id: o.id}).Cell(o.cell.X, o.cell.Y)
		runes := []rune(text)
		_, _, attrs := style.Decompose()
		return runes[0], runes[1:], fg.Reverse(attrs&tcell.AttrReverse != 0), 1
	}
	return primary, combining, style, width
}

// EnableMouse asks for the buttons, the wheel and the moves with a button
// held. tview would have every move of the pointer, and a frame for each.
func (s *Screen) EnableMouse(...tcell.MouseFlags) {
	s.Screen.EnableMouse(tcell.MouseButtonEvents | tcell.MouseDragEvents)
}

// PollEvent is the next event but for those of the focus, which it tells. A
// line feed among what is pasted is a new line, as a carriage return is:
// tview would leave it out.
func (s *Screen) PollEvent() tcell.Event {
	for {
		if len(s.ahead) > 0 {
			e := s.ahead[0]
			s.ahead = s.ahead[1:]
			return e
		}
		e := s.after
		if s.after = nil; e == nil {
			e = s.Screen.PollEvent()
		}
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
			if !s.pasting && beginsPath(e, runtime.GOOS) {
				return s.typedPath(e)
			}
		}
		return e
	}
}

// CellAspect is the width of a cell by its height: half, where the terminal
// does not tell its size in pixels.
func (s *Screen) CellAspect() float64 {
	if cell := s.CellPixels(); cell.X > 0 && cell.Y > 0 {
		// A terminal that tells nonsense draws no pencils.
		return min(max(float64(cell.X)/float64(cell.Y), 0.25), 1)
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
