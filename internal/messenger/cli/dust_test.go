// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"image"
	"math/bits"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/terminal"
)

// brailleScreen is a screen with the characters of Braille.
type brailleScreen struct{ *terminal.Screen }

func (brailleScreen) Braille() bool { return true }

func isDust(r rune) bool { return r > brailleBlank && r <= brailleBlank+0xff }

// dusty is a chat with a spoiler of twelve cells, on a clock of the test's.
func dusty(t *testing.T) (h *harness, now *time.Time) {
	text := "вот тайна и ответ тут █"
	store := &oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Text: text, Entities: []model.Entity{entity("spoiler", text, "тайна и отве")}},
	}}
	clock := testNow
	h = newHarnessOn(t, store, func(o *Options) { o.Now = func() time.Time { return clock } }, func(s *terminal.Screen) tcell.Screen { return brailleScreen{s} })
	h.open("Мама")
	return h, &clock
}

// dustRow is the dust between the words around it.
func (h *harness) dustRow() string {
	h.t.Helper()
	for _, row := range strings.Split(h.draw(), "\n") {
		if _, after, ok := strings.Cut(row, "вот "); ok {
			dust, _, _ := strings.Cut(after, "т тут █")
			return dust
		}
	}
	h.t.Fatal("no message")
	return ""
}

// Dust is all over a spoiler and nowhere else, and moves with the time alone.
func TestSpoilerDust(t *testing.T) {
	h, now := dusty(t)
	seen := map[string]bool{}
	for range 50 {
		row := h.dustRow()
		if again := h.dustRow(); again != row {
			t.Fatalf("%q became %q in no time", row, again)
		}
		if n := len([]rune(row)); n != 12 || strings.IndexFunc(row, func(r rune) bool { return !isDust(r) }) >= 0 {
			t.Fatalf("%d cells of dust: %q", n, row)
		}
		seen[row] = true
		*now = now.Add(dustStep)
	}
	if len(seen) < 45 {
		t.Errorf("%d different of 50", len(seen))
	}
	// A click on it uncovers what is there.
	x, y := h.find("вот ")
	h.want(h.click(x+8, y), "вот тайна и ответ тут █")
}

// It moves between frames without one, while the terminal has the keyboard;
// turned off, spoilers are filled plainly.
func TestSpoilerDustMovesByItself(t *testing.T) {
	h, now := dusty(t)
	due := func() bool {
		select {
		case <-h.a.dust.due:
			h.a.moveDust()
			return true
		case <-time.After(5 * dustStep):
			return false
		}
	}
	x, y := h.find("вот ")
	cell := func() (out string) {
		for i := range 12 {
			r, _, _, _ := h.screen.GetContent(x+4+i, y)
			out += string(r)
		}
		return out
	}
	was := cell()
	*now = now.Add(10 * dustStep)
	if !due() || cell() == was {
		t.Fatalf("it stands still: %q", was)
	}
	h.a.Focused(false)
	h.settle()
	due() // The one armed before.
	was = cell()
	*now = now.Add(10 * dustStep)
	if due() || cell() != was {
		t.Error("it moves out of sight")
	}
	h.a.Focused(true)
	h.settle()
	h.draw()
	if !due() {
		t.Error("it does not go on with the keyboard back")
	}
	h.a.Preferences.SetTerminal(preferences.Terminal{StillSpoilers: true})
	h.want(h.draw(), "вот ████████████т тут")
	due()
	if due() {
		t.Error("it moves turned off")
	}
}

// The points move by small steps and never leave all of a field at once.
func TestDustPoints(t *testing.T) {
	jumps := 0
	for i := range dustPoints {
		at := image.Pt(40, 7)
		before := dustPoint(at, i, 0)
		for step := int64(1); step < 400; step++ {
			p := dustPoint(at, i, step)
			if d := p.Sub(before); max(d.X, -d.X) > 1 || max(d.Y, -d.Y) > 1 {
				jumps++
			}
			if d := p.Sub(image.Pt(80, 28)); max(d.X, -d.X) > 6 || max(d.Y, -d.Y) > 8 {
				t.Fatalf("point %d is at %v of a cell at %v", i, p, at)
			}
			before = p
		}
	}
	// One for each life at most.
	if most := dustPoints * 400 / dustShort; jumps > most {
		t.Errorf("%d jumps, at most %d", jumps, most)
	}
	all := uint8(0)
	for _, row := range brailleDots {
		all |= row[0] | row[1]
	}
	if bits.OnesCount8(all) != 8 {
		t.Errorf("the dots are %08b", all)
	}
}

func BenchmarkDust(b *testing.B) {
	screen := tcell.NewSimulationScreen("")
	if err := screen.Init(); err != nil {
		b.Fatal(err)
	}
	screen.SetSize(200, 60)
	a := &App{Options: Options{Preferences: preferences.Memory(), Now: time.Now}, dust: newDust()}
	a.dust.screen = screen
	for x := range 48 {
		for y := range 14 {
			a.dust.cells[image.Pt(x, y)] = dustCell{}
		}
	}
	for b.Loop() {
		a.scatter()
	}
}

// fewColors is a screen of eight colors with Braille.
type fewColors struct{ brailleScreen }

func (fewColors) Colors() int { return 8 }

// Of eight colors the dust has that of the text alone: the gray there is would
// not be seen on white.
func TestDustOfFewColors(t *testing.T) {
	for _, few := range []bool{false, true} {
		screen := tcell.NewSimulationScreen("")
		if err := screen.Init(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(screen.Fini)
		a := &App{Options: Options{Preferences: preferences.Memory(), Now: func() time.Time { return testNow }}, dust: newDust()}
		var on tcell.Screen = brailleScreen{terminal.OnScreen(screen, nil)}
		if few {
			on = fewColors{on.(brailleScreen)}
		}
		for x := range 40 {
			on.SetContent(x, 0, spoilerMark, nil, cover)
		}
		a.drawDust(on)
		gray := 0
		for x := range 40 {
			r, _, style, _ := on.GetContent(x, 0)
			if fg, _, _ := style.Decompose(); fg != tcell.ColorDefault {
				gray++
			}
			if !isDust(r) {
				t.Fatalf("no dust in cell %d", x)
			}
		}
		if (gray == 0) != few {
			t.Errorf("few colors %v: %d gray cells", few, gray)
		}
	}
}
