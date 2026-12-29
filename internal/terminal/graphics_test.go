// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"regexp"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// line is the line to a terminal, which keeps what goes to it.
type line struct{ bytes.Buffer }

// take is the commands of the protocol sent since the last take.
func (l *line) take() (commands []string) {
	for _, m := range regexp.MustCompile(`(?:\x1b\[(\d+;\d+)H)?\x1b_G([^\x1b]*)\x1b\\`).FindAllStringSubmatch(l.String(), -1) {
		commands = append(commands, strings.TrimSpace(m[1]+" "+m[2]))
	}
	l.Reset()
	return commands
}

// graphicsScreen is a screen in memory on a terminal that knows the protocol.
func graphicsScreen(t *testing.T) (*Screen, *line, *int) {
	t.Helper()
	inner := tcell.NewSimulationScreen("")
	if err := inner.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(inner.Fini)
	inner.SetSize(20, 6)
	s, out, told := OnScreen(inner, nil), new(line), new(int)
	s.graphics = newGraphics(out, func() { *told++ })
	return s, out, told
}

func answer(s *Screen) { s.graphics.hear([]byte("\x1b_Gi=31;OK\x1b\\")) }

// draw draws a frame: g from a column and a row on, and over it words.
func draw(s *Screen, g *Graphic, x, y int, words string) {
	s.Clear()
	if g != nil {
		for row := range g.cells.Y {
			for column := range g.cells.X {
				text, style := g.Cell(column, row)
				r := []rune(text)
				s.SetContent(x+column, y+row, r[0], r[1:], style)
			}
		}
	}
	for i, r := range words {
		s.SetContent(i, 2, r, nil, tcell.StyleDefault)
	}
	s.Show()
}

func TestGraphicsAreAskedFor(t *testing.T) {
	for term, want := range map[string]bool{"xterm-256color": true, "xterm-kitty": true, "linux": false, "vt220": false, "tmux-256color": false, "screen": false, "rxvt": false} {
		if got := asksGraphics(term); got != want {
			t.Errorf("%s asked: %v", term, got)
		}
	}
	s, _, told := graphicsScreen(t)
	s.graphics.hear([]byte("\x1b_Gi=31;ENOTSUPPORTED:no\x1b\\\x1b[?62c"))
	if s.Graphics() {
		t.Error("a refusal is taken for the protocol")
	}
	// An answer comes in pieces, among the keys, and once.
	for _, part := range []string{"abc\x1b_Gi=3", "1;O", "K\x1b\\\x1b[6;1", "5;8t", "\x1b_Gi=31;OK\x1b\\"} {
		s.graphics.hear([]byte(part))
	}
	if !s.Graphics() || *told != 1 {
		t.Errorf("known %v, told %d times", s.Graphics(), *told)
	}
	if got := s.CellPixels(); got != image.Pt(8, 15) {
		t.Errorf("a cell of %v", got)
	}
}

// A picture arrives whole, in parts as small as the protocol asks.
func TestUpload(t *testing.T) {
	s, out, _ := graphicsScreen(t)
	im := image.NewRGBA(image.Rect(0, 0, 90, 60))
	noise := uint32(1)
	for i := range im.Pix {
		noise = noise*1664525 + 1013904223 // Which does not pack.
		im.Pix[i] = byte(noise >> 24)
		if i%4 == 3 {
			im.Pix[i] = 255
		}
	}
	if _, err := s.Upload(im, image.Pt(9, 3)); err == nil {
		t.Error("sent to a terminal that did not say it knows pictures")
	}
	answer(s)
	if _, err := s.Upload(im, image.Pt(9, 3)); err != nil {
		t.Fatal(err)
	}
	commands := out.take()
	if len(commands) < 3 || !strings.HasPrefix(commands[0], "a=t,t=d,f=100,i=1,q=2,m=1;") {
		t.Fatalf("%d commands, the first %.60q", len(commands), commands[0])
	}
	text := ""
	for i, c := range commands {
		keys, data, _ := strings.Cut(c, ";")
		if last := i == len(commands)-1; strings.HasSuffix(keys, "m=0") != last || len(data) > 4096 || !last && len(data)%4 != 0 {
			t.Errorf("part %d of %d: %s, %d bytes", i, len(commands), keys, len(data))
		}
		text += data
	}
	data, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	got, err := png.Decode(bytes.NewReader(data))
	if err != nil || got.Bounds() != im.Bounds() || got.At(17, 23) != im.At(17, 23) {
		t.Errorf("came as %v, %v", got.Bounds(), err)
	}
}

// The pictures on the screen follow the cells they are drawn in: moved,
// covered, cut at the edge, taken away.
func TestPlacements(t *testing.T) {
	s, out, _ := graphicsScreen(t)
	answer(s)
	g, err := s.Upload(image.NewRGBA(image.Rect(0, 0, 80, 60)), image.Pt(8, 4))
	if err != nil {
		t.Fatal(err)
	}
	out.take()
	step := func(what string, want ...string) {
		t.Helper()
		if got := out.take(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s:\n got %q\nwant %q", what, got, want)
		}
	}
	draw(s, g, 3, 1, "")
	step("shown", "a=d,d=a,q=2", "2;4 a=p,i=1,p=1,x=0,y=0,w=80,h=60,c=8,r=4,C=1,q=2")
	if r, _, _, _ := s.Screen.GetContent(4, 2); r != ' ' {
		t.Errorf("%q is under the picture", r)
	}
	draw(s, g, 3, 1, "")
	step("the same frame")
	draw(s, g, 3, 0, "")
	step("moved", "1;4 a=p,i=1,p=2,x=0,y=0,w=80,h=60,c=8,r=4,C=1,q=2", "a=d,d=i,i=1,p=1,q=2")
	draw(s, g, 3, -2, "")
	step("scrolled off above", "1;4 a=p,i=1,p=3,x=0,y=30,w=80,h=30,c=8,r=2,C=1,q=2", "a=d,d=i,i=1,p=2,q=2")
	draw(s, g, 3, 1, "12345")
	step("words over a part of a row",
		"2;4 a=p,i=1,p=4,x=0,y=0,w=80,h=15,c=8,r=1,C=1,q=2",
		"3;6 a=p,i=1,p=5,x=20,y=15,w=60,h=15,c=6,r=1,C=1,q=2",
		"4;4 a=p,i=1,p=6,x=0,y=30,w=80,h=30,c=8,r=2,C=1,q=2",
		"a=d,d=i,i=1,p=3,q=2")
	draw(s, nil, 0, 0, "")
	if got := out.take(); len(got) != 3 {
		t.Errorf("taken away: %q", got)
	}

	// A terminal whose size changed has them anew.
	draw(s, g, 3, 1, "")
	out.take()
	s.Screen.(tcell.SimulationScreen).SetSize(30, 8)
	draw(s, g, 3, 1, "")
	step("another size", "a=d,d=a,q=2", "2;4 a=p,i=1,p=8,x=0,y=0,w=80,h=60,c=8,r=4,C=1,q=2")

	s.Free(g)
	draw(s, g, 3, 1, "")
	step("let go of", "a=d,d=i,i=1,p=8,q=2", "a=d,d=I,i=1,q=2")
	if out.Len() != 0 {
		t.Error("something is left")
	}
}

// While a picture is on its way nothing else of the protocol is sent; the
// frame that had something to place is drawn again after.
func TestFrameDoesNotCutAnUpload(t *testing.T) {
	s, out, told := graphicsScreen(t)
	answer(s)
	g, err := s.Upload(image.NewRGBA(image.Rect(0, 0, 8, 8)), image.Pt(2, 2))
	if err != nil {
		t.Fatal(err)
	}
	out.take()
	*told = 0
	s.graphics.commands.Lock()
	draw(s, g, 0, 0, "")
	if got := out.take(); len(got) != 0 {
		t.Errorf("sent into an upload: %q", got)
	}
	s.graphics.commands.Unlock()
	if _, err := s.Upload(image.NewRGBA(image.Rect(0, 0, 8, 8)), image.Pt(2, 2)); err != nil || *told != 1 {
		t.Errorf("asked for a frame %d times, %v", *told, err)
	}
	out.take()
	draw(s, g, 0, 0, "")
	if got := out.take(); len(got) != 2 {
		t.Errorf("the frame after: %q", got)
	}
}

// The terminal is given back without pictures, and an upload that goes on
// writes nothing to it.
func TestFiniForgetsPictures(t *testing.T) {
	s, out, _ := graphicsScreen(t)
	answer(s)
	im := image.NewRGBA(image.Rect(0, 0, 8, 8))
	if _, err := s.Upload(im, image.Pt(2, 2)); err != nil {
		t.Fatal(err)
	}
	out.take()
	s.graphics.close()
	if got := fmt.Sprint(out.take()); got != "[a=d,d=A,q=2 a=d,d=I,i=1,q=2]" {
		t.Errorf("sent %s", got)
	}
	if _, err := s.Upload(im, image.Pt(2, 2)); err == nil || out.Len() != 0 {
		t.Errorf("sent after the end: %v, %d bytes", err, out.Len())
	}
}

// What others wrote cannot pass for a picture.
func TestTextIsNoPicture(t *testing.T) {
	text, _ := (&Graphic{id: 1}).Cell(0, 0)
	if got := Clean("a" + text + "b"); strings.ContainsRune(got, graphicRune) {
		t.Errorf("%q", got)
	}
}

// Pictures beside one another, as an album's, are each its own, whatever
// their heights.
func TestPicturesSideBySide(t *testing.T) {
	s, out, _ := graphicsScreen(t)
	answer(s)
	var both []*Graphic
	for _, cells := range []image.Point{{4, 3}, {5, 2}} {
		g, err := s.Upload(image.NewRGBA(image.Rect(0, 0, 10*cells.X, 15*cells.Y)), cells)
		if err != nil {
			t.Fatal(err)
		}
		both = append(both, g)
	}
	out.take()
	s.Clear()
	for i, g := range both {
		for row := range g.cells.Y {
			for column := range g.cells.X {
				text, style := g.Cell(column, row)
				r := []rune(text)
				s.SetContent(1+5*i+column, 1+row, r[0], r[1:], style)
			}
		}
	}
	s.Show()
	want := []string{"a=d,d=a,q=2", "2;7 a=p,i=2,p=1,x=0,y=0,w=50,h=30,c=5,r=2,C=1,q=2", "2;2 a=p,i=1,p=2,x=0,y=0,w=40,h=45,c=4,r=3,C=1,q=2"}
	if got := out.take(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestTextColors(t *testing.T) {
	s, _, _ := graphicsScreen(t)
	if text, ground := s.TextColors(); text != nil || ground != nil {
		t.Errorf("not told, they are %v and %v", text, ground)
	}
	s.graphics.hear([]byte("\x1b]10;rgb:fcfc/ff"))
	s.graphics.hear([]byte("ff/0000\x1b\\\x1b]11;rgb:00/00/00\x07"))
	text, ground := s.TextColors()
	if text != (color.RGBA{0xfc, 0xff, 0, 0xff}) || ground != (color.RGBA{0, 0, 0, 0xff}) {
		t.Errorf("told %v and %v", text, ground)
	}
}

// A widget may read a cell of a picture and write it again, as tview's table
// does to color a row: the picture stays. In another color it is no picture's,
// and nothing is there.
func TestPictureCellsWrittenAgain(t *testing.T) {
	s, out, _ := graphicsScreen(t)
	answer(s)
	g, err := s.Upload(image.NewRGBA(image.Rect(0, 0, 20, 15)), image.Pt(2, 1))
	if err != nil {
		t.Fatal(err)
	}
	out.take()
	frame := func(change func(tcell.Style) tcell.Style) []string {
		s.Clear()
		for x := range 2 {
			text, style := g.Cell(x, 0)
			s.SetContent(3+x, 1, []rune(text)[0], []rune(text)[1:], style)
		}
		for x := range 20 {
			r, more, style, _ := s.GetContent(x, 1)
			s.SetContent(x, 1, r, more, change(style))
		}
		s.Show()
		return out.take()
	}
	if got := frame(func(style tcell.Style) tcell.Style { return style.Background(tcell.ColorNavy) }); len(got) != 2 || !strings.HasPrefix(got[1], "2;4 a=p,i=1,") || !strings.Contains(got[1], "c=2,r=1") {
		t.Errorf("written again, it is %q", got)
	}
	// A row in reverse is so under it.
	frame(func(style tcell.Style) tcell.Style { return style.Reverse(true) })
	if _, _, style, _ := s.Screen.GetContent(3, 1); style != tcell.StyleDefault.Reverse(true).Bold(true) {
		t.Errorf("under it is %v", style)
	}
	if _, _, style, _ := s.GetContent(3, 1); style != tcell.StyleDefault.Foreground(tcell.NewHexColor(1)).Reverse(true) {
		t.Errorf("read again it is in %v", style)
	}
	frame(func(style tcell.Style) tcell.Style { return style.Foreground(tcell.ColorRed) })
	if r, _, _, _ := s.Screen.GetContent(3, 1); r != ' ' {
		t.Errorf("of another color it is %q", r)
	}
}

// A picture that moves is sent once, and each step puts another frame of it
// where it is, and nothing else; its cells tell that they changed, in a row in
// reverse too.
func TestMovingPicture(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		s, out, _ := graphicsScreen(t)
		answer(s)
		still, err := s.Upload(image.NewRGBA(image.Rect(0, 0, 20, 15)), image.Pt(2, 1))
		if err != nil {
			t.Fatal(err)
		}
		g, err := s.UploadFrames(image.NewRGBA(image.Rect(0, 0, 60, 15)), 3, image.Pt(2, 1))
		if err != nil {
			t.Fatal(err)
		}
		frame := func(pictures ...*Graphic) {
			s.Clear()
			for i, p := range pictures {
				for x := range 2 {
					text, style := p.Cell(x, 0)
					s.SetContent(3*i+x, 1, []rune(text)[0], []rune(text)[1:], style.Reverse(reverse))
				}
			}
			s.Show()
		}
		under := func(x int) tcell.Style { _, _, style, _ := s.Screen.GetContent(x, 1); return style }
		frame(still)
		if s.Moves() {
			t.Error("a still moves")
		}
		frame(still, g)
		if !s.Moves() {
			t.Error("it does not move")
		}
		out.take()
		number := 2
		for step, x := range []int{1: 20, 2: 40, 3: 0, 4: 20} {
			if step == 0 {
				continue
			}
			was, wasStill := under(3), under(0)
			s.Step(int64(step))
			s.Show()
			number++
			want := []string{fmt.Sprintf("2;4 a=p,i=2,p=%d,x=%d,y=0,w=20,h=15,c=2,r=1,C=1,q=2", number, x), fmt.Sprintf("a=d,d=i,i=2,p=%d,q=2", number-1)}
			if got := out.take(); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("step %d:\n got %q\nwant %q", step, got, want)
			}
			if under(3) == was || under(0) != wasStill {
				t.Errorf("step %d, reverse %v: the cells under it changed %v, under the still %v", step, reverse, under(3) != was, under(0) != wasStill)
			}
		}
		// A frame drawn between two steps, and the same step again.
		frame(still, g)
		s.Step(4)
		s.Show()
		if got := out.take(); len(got) != 0 {
			t.Errorf("with no step: %q", got)
		}
		frame(still)
		if s.Moves() {
			t.Error("it moves, not shown")
		}
	}
}
