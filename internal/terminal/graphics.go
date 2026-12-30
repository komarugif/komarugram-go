// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"
)

// Pictures in pixels, by kitty's graphics protocol
// (https://sw.kovidgoyal.net/kitty/graphics-protocol/): what kitty, Ghostty,
// WezTerm, Konsole and others know.
//
// A picture is sent once (Upload) and drawn as text is, a cell at a time
// (Graphic.Cell): it scrolls, and what is drawn over a part of it covers that
// part. What of it is on the screen is worked out of the cells as a frame is
// shown, and put there as rectangles of the picture. The protocol has cells of
// its own for this, Unicode placeholders, but Konsole says it knows them and
// draws boxes.

// Graphic is a picture the terminal has.
type Graphic struct {
	id uint32
	// cells is the room it takes, and pixels its size, of one frame when it
	// has more, which lie side by side in what the terminal keeps.
	cells, pixels image.Point
	frames        int
	// reel are the frames of one that has each apart, nil for the others.
	reel *reel
	// sixels is the picture for a terminal that keeps none, and under what
	// shows in its place while it moves, nil for nothing.
	sixels *sixels
	under  func(column, row int) (string, tcell.Style)
}

const (
	// graphicRune is the character of a picture's cell, kitty's placeholder.
	// Clean takes it out of what others wrote.
	graphicRune = '\U0010eeee'
	// digits are marks that are drawn over a character and so stay with it:
	// the first tells the row of the picture, the second its column.
	digits = '\U000e0100'
	// MaxGraphicCells is how many digits there are.
	MaxGraphicCells = 240
)

// Cell is the text and the style of the cell of g at a column and a row of
// it, to be drawn as any other text.
func (g *Graphic) Cell(column, row int) (string, tcell.Style) {
	return string([]rune{graphicRune, digits + rune(row), digits + rune(column)}), tcell.StyleDefault.Foreground(tcell.NewHexColor(int32(g.id)))
}

// owner is what a cell of the screen shows of a picture; id is 0 for none.
type owner struct {
	id   uint32
	cell image.Point
}

// placement is a part of a picture, in its cells, at a cell of the screen, and
// which of its frames shows: sent is the number the terminal knows that by,
// and frame the place in what goes by it.
type placement struct {
	id, sent uint32
	at       image.Point
	part     image.Rectangle
	frame    int
}

// frameAt is the frame of g that shows at a step.
func (g *Graphic) frameAt(step int64) int {
	if g.frames <= 1 {
		return 0
	}
	return int(step % int64(g.frames))
}

// showing is where the frame of g that shows at a step is, as placement has
// it; false when there is none yet. The graphics are locked.
func (g *Graphic) showing(step int64) (sent uint32, frame int, ok bool) {
	if g.reel != nil {
		sent, ok = g.reel.showing()
		return sent, 0, ok
	}
	return g.id, g.frameAt(step), true
}

// graphics are the pictures of a screen. All but the uploads belong to the
// goroutine that draws.
type graphics struct {
	out io.Writer
	// known is set once the terminal has said that it knows the protocol.
	known atomic.Bool
	// cellW and cellH are a cell in pixels, as the terminal answered.
	cellW, cellH atomic.Int32
	// sixel is set once a terminal without the protocol has said all it does
	// of sixels, asked for it. colors is how many it has, and mostW and mostH
	// how large a picture may be; usual is for one that does not tell.
	sixel                atomic.Bool
	asked                bool
	colors, mostW, mostH atomic.Int32
	usual                int
	// text and ground are the terminal's colors, 0 for one not told: see
	// hearColors.
	text, ground atomic.Int32
	// told asks for a frame: the terminal answered, or an upload ended that
	// one waited for. tail is the last of what the terminal sent.
	told func()
	tail []byte

	// commands is held by an upload to its end: nothing else of the protocol
	// may come between its parts. A frame does not wait for it, and leaves
	// what it has to place to the one after, which behind asks for.
	commands sync.Mutex
	behind   atomic.Bool
	// reels is held by each frame of a reel on its way, and caught told by a
	// frame of the screen that placed its pictures: see addFrame.
	reels  sync.Mutex
	caught chan struct{}

	mu    sync.Mutex // Guards what follows.
	sent  map[uint32]*Graphic
	freed []uint32
	last  uint32
	// lastFrame is the number of the last frame of a reel, over firstFrame.
	lastFrame uint32
	closed    bool

	grid []owner
	size image.Point
	// shown are the placements on the screen, by their numbers.
	shown  map[placement]uint32
	number uint32
	// since is when each placement of sixels came to be where it is, and
	// waiting is set while a frame is to come for those that settle.
	since   map[placement]time.Time
	waiting atomic.Bool
	now     func() time.Time
	// step is what the frames of the pictures that move are told by, and turns
	// how many times it changed.
	step  int64
	turns int
	// lost is set until what is shown was put on the screen again.
	lost bool
}

func newGraphics(out io.Writer, told func()) *graphics {
	return &graphics{out: out, told: told, usual: 16, sent: map[uint32]*Graphic{}, shown: map[placement]uint32{}, caught: make(chan struct{}, 1),
		since: map[placement]time.Time{}, now: time.Now}
}

// queryID is the number the question goes under.
const queryID = 31

// question asks the terminal whether it knows the protocol, by a picture of a
// pixel that is not kept, and how large a cell is.
const question = "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\\x1b[16t" + askColors

var (
	answered = regexp.MustCompile(`\x1b_Gi=31[^;\x1b]*;OK\x1b\\`)
	cellSize = regexp.MustCompile(`\x1b\[6;(\d{1,4});(\d{1,4})t`)
	ownColor = regexp.MustCompile(`\x1b\](1[01]);rgb:([0-9a-fA-F]{2,4})/([0-9a-fA-F]{2,4})/([0-9a-fA-F]{2,4})(?:\x07|\x1b\\)`)
)

// askColors asks for the colors of the text and of what is behind it.
const askColors = "\x1b]10;?\x1b\\\x1b]11;?\x1b\\"

// hearColors looks for them, which tcell passes over.
func (g *graphics) hearColors() {
	for _, m := range ownColor.FindAllSubmatch(g.tail, -1) {
		var c int32 = 1
		for _, part := range m[2:] {
			// The first two digits of however many.
			v, _ := strconv.ParseUint(string(part[:2]), 16, 8)
			c = c<<8 | int32(v)
		}
		if string(m[1]) == "10" {
			g.text.Store(c)
		} else {
			g.ground.Store(c)
		}
	}
}

// TextColors are the colors of the text and of what is behind it, nil for one
// the terminal did not tell.
func (s *Screen) TextColors() (text, ground color.Color) {
	of := func(c int32) color.Color {
		if c == 0 {
			return nil
		}
		return color.RGBA{uint8(c >> 16), uint8(c >> 8), uint8(c), 0xff}
	}
	if s.graphics == nil {
		return nil, nil
	}
	return of(s.graphics.text.Load()), of(s.graphics.ground.Load())
}

// asksGraphics reports whether the terminal named term is asked: an old one
// would print the question. tmux and screen keep it from the terminal they
// are in.
func asksGraphics(term string) bool {
	return !strings.HasPrefix(term, "tmux") && !strings.HasPrefix(term, "screen") &&
		hasModernName(term)
}

// hear looks for the answers in what the terminal sends. Those of the protocol
// are left there, which tcell passes over; of the others see tty.
func (g *graphics) hear(b []byte) {
	const longest = 160
	g.tail = append(g.tail, b...)
	if m := cellSize.FindSubmatch(g.tail); m != nil {
		h, _ := strconv.Atoi(string(m[1]))
		w, _ := strconv.Atoi(string(m[2]))
		g.cellW.Store(int32(w))
		g.cellH.Store(int32(h))
	}
	if answered.Match(g.tail) && !g.known.Swap(true) {
		g.told()
	}
	g.hearColors()
	g.hearSixels()
	if len(g.tail) > longest {
		g.tail = append(g.tail[:0], g.tail[len(g.tail)-longest:]...)
	}
}

// write sends commands, unless the screen was given back.
func (g *graphics) write(b []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return errClosed
	}
	_, err := g.out.Write(b)
	return err
}

var errClosed = errors.New("terminal: the screen is closed")

// chunk is how much of a picture goes in one command, as the protocol limits
// it.
const chunk = 4096

// upload sends im, so many frames side by side, to be shown in cells.
func (g *graphics) upload(im image.Image, frames int, cells image.Point) (*Graphic, error) {
	text, err := packed(im)
	if err != nil {
		return nil, err
	}
	g.mu.Lock()
	g.last++
	size := im.Bounds().Size()
	p := &Graphic{id: g.last, cells: cells, pixels: image.Pt(size.X/frames, size.Y), frames: frames}
	g.mu.Unlock()
	if err := g.send(p.id, text); err != nil {
		return nil, err
	}
	g.mu.Lock()
	g.sent[p.id] = p
	g.mu.Unlock()
	return p, nil
}

// packed is im as the protocol takes it.
func packed(im image.Image) (string, error) {
	var data bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&data, im); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(data.Bytes()), nil
}

// send sends a picture packed as text, for the terminal to keep as id.
func (g *graphics) send(id uint32, text string) error {
	g.commands.Lock()
	defer g.commands.Unlock()
	head := fmt.Sprintf("a=t,t=d,f=100,i=%d,", id)
	for text != "" {
		part := text[:min(chunk, len(text))]
		text = text[len(part):]
		more := 0
		if text != "" {
			more = 1
		}
		// The keys go between parts: the terminal is not held for the whole
		// of a picture on a slow line.
		if err := g.write(fmt.Appendf(nil, "\x1b_G%sq=2,m=%d;%s\x1b\\", head, more, part)); err != nil {
			return err
		}
		head = ""
	}
	return nil
}

// free has the terminal let go of p, with the next frame.
func (g *graphics) free(p *Graphic) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.sent[p.id] != nil {
		delete(g.sent, p.id)
		switch {
		case p.sixels != nil:
		case p.reel != nil:
			g.freed = append(g.freed, p.reel.frames...)
			p.reel.tell()
		default:
			g.freed = append(g.freed, p.id)
		}
	}
}

// begin starts a frame of w by h cells, with no pictures on it.
func (g *graphics) begin(w, h int) {
	if g.size != image.Pt(w, h) || len(g.grid) != w*h {
		g.size, g.grid = image.Pt(w, h), make([]owner, max(w*h, 0))
		return
	}
	clear(g.grid)
}

// own has the cell at x, y show o.
func (g *graphics) own(x, y int, o owner) {
	if x >= 0 && y >= 0 && x < g.size.X && y < g.size.Y && len(g.grid) == g.size.X*g.size.Y {
		g.grid[y*g.size.X+x] = o
	}
}

// owner is what the cell at x, y shows.
func (g *graphics) owner(x, y int) owner {
	if x >= 0 && y >= 0 && x < g.size.X && y < g.size.Y && len(g.grid) == g.size.X*g.size.Y {
		return g.grid[y*g.size.X+x]
	}
	return owner{}
}

// graphicCell reads what Graphic.Cell made.
func graphicCell(primary rune, combining []rune, style tcell.Style) (owner, bool) {
	fg, _, _ := style.Decompose()
	if primary != graphicRune || len(combining) != 2 || !fg.IsRGB() {
		return owner{}, false
	}
	return owner{id: uint32(fg.Hex()), cell: image.Pt(int(combining[1]-digits), int(combining[0]-digits))}, true
}

// placements are the rectangles of the pictures the cells show: the runs of
// each row, joined with those they go on from.
func (g *graphics) placements() []placement {
	var done, open []placement
	for y := range g.size.Y {
		var row []placement
		for x := 0; x < g.size.X; {
			o := g.grid[y*g.size.X+x]
			if o.id == 0 {
				x++
				continue
			}
			n := 1
			for x+n < g.size.X && g.grid[y*g.size.X+x+n] == (owner{o.id, o.cell.Add(image.Pt(n, 0))}) {
				n++
			}
			row = append(row, placement{id: o.id, at: image.Pt(x, y), part: image.Rectangle{Min: o.cell, Max: o.cell.Add(image.Pt(n, 1))}})
			x += n
		}
		for _, p := range open {
			i := slices.IndexFunc(row, func(r placement) bool {
				return r.id == p.id && r.at.X == p.at.X && r.part.Min == image.Pt(p.part.Min.X, p.part.Max.Y) && r.part.Dx() == p.part.Dx()
			})
			if i < 0 {
				done = append(done, p)
				continue
			}
			p.part.Max.Y++
			row[i] = p
		}
		open = row
	}
	return append(done, open...)
}

// flush brings the pictures on the screen to those of the frame. again is set
// when the terminal lost those it had, as its size changed.
func (g *graphics) flush(again bool) {
	g.lost = g.lost || again
	if !g.known.Load() {
		return
	}
	if !g.commands.TryLock() {
		g.behind.Store(true)
		return
	}
	defer g.commands.Unlock()
	placements := g.placements()
	g.mu.Lock()
	sent, freed := make(map[uint32]*Graphic, len(g.sent)), g.freed
	for id, p := range g.sent {
		sent[id] = p
	}
	g.freed = nil
	for i, p := range placements {
		if of := sent[p.id]; of != nil {
			placements[i].sent, placements[i].frame, _ = of.showing(g.step)
		}
	}
	g.mu.Unlock()

	var b bytes.Buffer
	if g.lost {
		g.lost = false
		b.WriteString("\x1b_Ga=d,d=a,q=2\x1b\\")
		clear(g.shown)
	}
	wanted := map[placement]bool{}
	for _, p := range placements {
		of := sent[p.id]
		if p.sent == 0 || p.part.Max.X > of.cells.X || p.part.Max.Y > of.cells.Y {
			continue
		}
		wanted[p] = true
		if g.shown[p] != 0 {
			continue
		}
		g.number++
		g.shown[p] = g.number
		from := image.Pt(p.part.Min.X*of.pixels.X/of.cells.X, p.part.Min.Y*of.pixels.Y/of.cells.Y)
		to := image.Pt(p.part.Max.X*of.pixels.X/of.cells.X, p.part.Max.Y*of.pixels.Y/of.cells.Y)
		fmt.Fprintf(&b, "\x1b[%d;%dH\x1b_Ga=p,i=%d,p=%d,x=%d,y=%d,w=%d,h=%d,c=%d,r=%d,C=1,q=2\x1b\\",
			p.at.Y+1, p.at.X+1, p.sent, g.number, p.frame*of.pixels.X+from.X, from.Y, max(to.X-from.X, 1), max(to.Y-from.Y, 1), p.part.Dx(), p.part.Dy())
	}
	// Those gone go after the new ones came: one that moved does not blink.
	for p, number := range g.shown {
		if !wanted[p] {
			delete(g.shown, p)
			fmt.Fprintf(&b, "\x1b_Ga=d,d=i,i=%d,p=%d,q=2\x1b\\", p.sent, number)
		}
	}
	for _, id := range freed {
		fmt.Fprintf(&b, "\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id)
	}
	if b.Len() > 0 {
		// The cursor and the style are left as tcell knows them.
		g.write(append(append([]byte("\x1b7"), b.Bytes()...), "\x1b8"...))
	}
	select {
	case g.caught <- struct{}{}:
	default:
	}
}

// close takes the pictures off the screen and lets the terminal forget them.
// An upload under way stops.
func (g *graphics) close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return
	}
	g.closed = true
	if !g.known.Load() || g.last == 0 {
		return
	}
	var b bytes.Buffer
	b.WriteString("\x1b_Ga=d,d=A,q=2\x1b\\")
	for id, p := range g.sent {
		ids := []uint32{id}
		if p.reel != nil {
			ids = p.reel.frames
			p.reel.tell()
		}
		for _, id := range ids {
			fmt.Fprintf(&b, "\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id)
		}
	}
	g.out.Write(b.Bytes())
}

// tty is the terminal's device, listened to for the answers, and written to
// by the screen and by uploads, a write at a time.
type tty struct {
	tcell.Tty
	mu    sync.Mutex
	heard func([]byte)
	// held is the start of an answer whose end is yet to come.
	held []byte
}

var (
	// answers are to the questions about sixels. tcell takes their last letter
	// for a key: the attributes are Shift+Right to it.
	answers = regexp.MustCompile(`\x1b\[\?[\d;]*[cS]`)
	// answerBegun is one cut by the end of what was read. No key starts so.
	answerBegun = regexp.MustCompile(`\x1b\[\?[\d;]*$`)
)

// Read reads the keys, without the answers among them. None may be read with
// no error, which tcell takes for nothing pressed.
func (t *tty) Read(b []byte) (int, error) {
	n, err := t.Tty.Read(b)
	if n <= 0 {
		return n, err
	}
	t.heard(b[:n])
	if len(t.held) == 0 && !bytes.Contains(b[:n], []byte("\x1b[?")) {
		return n, err
	}
	rest := answers.ReplaceAll(append(t.held, b[:n]...), nil)
	t.held = nil
	if at := answerBegun.FindIndex(rest); at != nil {
		t.held = bytes.Clone(rest[at[0]:])
		rest = rest[:at[0]]
	}
	// What was held was no answer, and there is no room for it: it is dropped,
	// for no key starts so.
	return copy(b, rest), err
}

func (t *tty) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.Tty.Write(b)
}

// Graphics reports whether the terminal shows pictures by kitty's protocol.
func (s *Screen) Graphics() bool { return s.graphics != nil && s.graphics.known.Load() }

// CellPixels is the size of a cell, as well as it is known.
func (s *Screen) CellPixels() image.Point {
	if t, ok := s.Tty(); ok {
		if size, err := t.WindowSize(); err == nil && size.Width > 0 && size.Height > 0 {
			if w, h := size.CellDimensions(); w > 0 && h > 0 {
				return image.Pt(w, h)
			}
		}
	}
	if g := s.graphics; g != nil {
		if w, h := int(g.cellW.Load()), int(g.cellH.Load()); w > 0 && h > 0 {
			return image.Pt(w, h)
		}
	}
	return image.Point{}
}

// Upload sends im to the terminal, to be shown in cells, no more than
// MaxGraphicCells each way. It takes as long as the line to the terminal
// does: it is not for the goroutine that draws.
func (s *Screen) Upload(im image.Image, cells image.Point) (*Graphic, error) {
	if s.Sixel() {
		return s.graphics.keep(im, cells), nil
	}
	return s.UploadFrames(im, 1, cells)
}

// UploadFrames is Upload for a picture that moves: im has so many frames of the
// same size side by side, and Step goes from one to another. The terminal has
// to keep pictures, by kitty's protocol: each is sent once.
func (s *Screen) UploadFrames(im image.Image, frames int, cells image.Point) (*Graphic, error) {
	if !s.Graphics() {
		return nil, errors.New("terminal: it shows no pictures")
	}
	g, err := s.graphics.upload(im, frames, cells)
	if s.graphics.behind.Swap(false) {
		s.graphics.told()
	}
	return g, err
}

// Moves reports whether there is a picture that moves on the screen.
func (s *Screen) Moves() bool {
	if !s.Graphics() {
		return false
	}
	for _, o := range s.graphics.grid {
		if s.graphics.moving(o.id) != nil {
			return true
		}
	}
	return false
}

// Step has the pictures that move show the frame of a step, counted by the
// caller, on the frame of the screen there is; Show shows it. It belongs to the
// goroutine that draws.
func (s *Screen) Step(step int64) {
	g := s.graphics
	if !s.Graphics() || step == g.step {
		return
	}
	was := g.step
	g.step = step
	g.turns++
	turned := g.turnReels(step - was)
	for i, o := range g.grid {
		if o.cell.X != 0 {
			continue
		}
		if of := g.moving(o.id); of != nil && (turned[o.id] || of.frameAt(was) != of.frameAt(step)) {
			// Written again, the first cell of each row tells that it changed.
			x, y := i%g.size.X, i/g.size.X
			r, more, style, _ := s.GetContent(x, y)
			s.SetContent(x, y, r, more, style)
		}
	}
}

// moving is the picture id if it moves, nil otherwise.
func (g *graphics) moving(id uint32) *Graphic {
	if id == 0 {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if of := g.sent[id]; of != nil && (of.frames > 1 || of.reel != nil && !of.reel.still()) {
		return of
	}
	return nil
}

// Free has the terminal forget g.
func (s *Screen) Free(g *Graphic) {
	if s.graphics != nil {
		s.graphics.free(g)
	}
}

// Clear implements tcell.Screen: it starts a frame.
func (s *Screen) Clear() {
	if s.graphics != nil {
		s.graphics.begin(s.Size())
	}
	s.Screen.Clear()
}

// Show implements tcell.Screen: it shows the frame, and its pictures over it.
func (s *Screen) Show() {
	s.ending.Lock()
	defer s.ending.Unlock()
	if s.ended {
		return
	}
	if s.graphics == nil {
		s.Screen.Show()
		return
	}
	size := image.Pt(s.Size())
	again := s.shownAt != size
	s.shownAt = size
	if s.Sixel() {
		s.graphics.paint(s, again)
		return
	}
	s.Screen.Show()
	s.graphics.flush(again)
}

// Sync implements tcell.Screen: what the terminal shows is drawn anew.
func (s *Screen) Sync() {
	s.ending.Lock()
	defer s.ending.Unlock()
	if s.ended {
		return
	}
	if s.Sixel() {
		s.graphics.paint(s, true)
		return
	}
	s.Screen.Sync()
	if s.graphics != nil {
		s.graphics.flush(true)
	}
}

// Fini implements tcell.Screen: it gives the terminal back.
func (s *Screen) Fini() {
	s.ending.Lock()
	defer s.ending.Unlock()
	s.ended = true
	if s.graphics != nil {
		s.graphics.close()
	}
	s.Screen.Fini()
}

// term is the terminal's name.
func term() string { return os.Getenv("TERM") }
