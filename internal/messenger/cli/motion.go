// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"image"
	"image/draw"
	"time"

	"komarugram/internal/messenger/model"
)

// What moves between frames by itself, the dust of spoilers, custom emoji, GIFs
// (gif.go) and stickers (sticker.go): a step of all draws no widget and asks the store for nothing.
//
// Emoji move where the terminal keeps the pictures sent to it: it has all the
// frames of one side by side in a picture, and is told which of them to show.
// So a step costs about a hundred bytes for each emoji, whatever is in it. By
// sixels each frame would go to the terminal anew: there emoji stand still.

const (
	// motionStep is how long each step shows. Konsole paints all of its window
	// anew whenever a picture changes, one or many: twice as many steps cost it
	// twice as much, and so would a clock for each kind of what moves.
	motionStep = 100 * time.Millisecond
	// mostFrames is how many are kept of an emoji: Telegram's take three
	// seconds at most, thirty of them.
	mostFrames = 60
	// slowLine is how much longer than a step takes the next one waits: a slow
	// line to the terminal has room for the keys and the rest.
	slowLine = 4
)

// motion is told, by due, as the next step is to be; armed is set while that is
// awaited, and belongs to Run's goroutine.
type motion struct {
	due   chan struct{}
	armed bool
}

func newMotion() motion { return motion{due: make(chan struct{}, 1)} }

// movesEmoji reports whether custom emoji move.
func (a *App) movesEmoji() bool {
	return a.keepsPictures() && !a.Preferences.Global().Terminal.StillEmoji
}

// movesGIFs reports whether GIFs play.
func (a *App) movesGIFs() bool {
	return a.keepsPictures() && !a.Preferences.Global().Terminal.StillGIFs
}

// keepsPictures reports whether the terminal keeps pictures: only then they
// may move.
func (a *App) keepsPictures() bool { return a.pictures.canvas != nil && !a.pictures.still }

// moves reports whether any pictures are to.
func (a *App) moves() bool { return a.movesEmoji() || a.movesGIFs() || a.movesStickers() }

// moveOn has the next step be after a while, if there is anything to move and
// the terminal has the keyboard: out of sight it would only cost.
func (a *App) moveOn(after time.Duration) {
	m := &a.motion
	if m.armed || !a.focused || len(a.dust.cells) == 0 && !(a.moves() && a.pictures.canvas.Moves()) {
		return
	}
	m.armed = true
	time.AfterFunc(after, func() { m.due <- struct{}{} })
}

// move draws the next step on the frame there is.
func (a *App) move() {
	a.motion.armed = false
	if !a.focused || a.quit || a.dust.screen == nil {
		return
	}
	began := time.Now()
	if a.moves() {
		a.pictures.canvas.Step(a.Now().UnixMilli() / motionStep.Milliseconds())
	}
	a.scatter()
	a.dust.screen.Show()
	a.moveOn(max(motionStep, slowLine*time.Since(began)))
}

// steps is how many steps c takes, a whole number for its end to meet its
// beginning, and step its picture at one.
func (c *clip) steps() int {
	return min(max(int((c.long+motionStep/2)/motionStep), 1), mostFrames)
}

func (c *clip) step(i int) (*image.RGBA, error) {
	return c.frame(min(c.long, mostFrames*motionStep) * time.Duration(i) / time.Duration(c.steps()))
}

// strip is the frames of a sticker that moves side by side, one for each step,
// and how many they are. Each is of size, as drawn makes it.
func (s *stickers) strip(ctx context.Context, media *model.MessageMedia, data []byte, size image.Point, drawn func(*image.RGBA) image.Image) (*image.RGBA, int, error) {
	s.strips.Lock()
	defer s.strips.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	px := min(size.X, size.Y)
	c, err := s.open(ctx, media, data, image.Pt(px, px))
	if err != nil {
		return nil, 0, err
	}
	defer c.close()
	if c.long <= 0 {
		return nil, 0, errors.New("no frames")
	}
	n := c.steps()
	strip := image.NewRGBA(image.Rect(0, 0, n*size.X, size.Y))
	for i := range n {
		im, err := c.step(i)
		if err != nil {
			return nil, 0, err
		}
		one := drawn(im)
		draw.Draw(strip, image.Rect(i*size.X, 0, (i+1)*size.X, size.Y), one, one.Bounds().Min, draw.Src)
	}
	return strip, n, nil
}
