// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"image"
	"image/color"
	"io"
	"time"

	"komarugram/internal/messenger/model"
)

// Stickers show among the messages as other pictures do, but for what is
// transparent in them, and those that move play as GIFs do (gif.go).

// stickerBox is the most cells a sticker takes: less than a photo, as in the
// windows.
var stickerBox = image.Pt(20, 10)

// movesStickers reports whether stickers play.
func (a *App) movesStickers() bool {
	return a.keepsPictures() && !a.Preferences.Global().Terminal.StillStickers
}

// errNoGround is why a sticker is left to characters: by sixels a picture has
// nothing transparent.
var errNoGround = errors.New("the terminal did not tell what is behind the text")

// drawSticker draws the sticker in data for draw, whose picture one is under
// key, on canvas unless it is of characters, over ground where the terminal
// shows nothing through it, and in the color of the text when it has none of its
// own. It is done aside; what it returns is for Run's
// goroutine.
func (a *App) drawSticker(ctx context.Context, media *model.MessageMedia, data []byte, key pictureKey, one *picture, canvas canvas, text, ground color.Color) func() {
	p := &a.pictures
	failed := func(err error) func() { return func() { one.err = err } }
	if key.cell == (image.Point{}) {
		im, err := a.stickers.still(ctx, media, data, image.Pt(key.size.X*cellPixels, key.size.Y*2*cellPixels), key.step)
		if err != nil {
			return failed(err)
		}
		if media.TextColor {
			tint(im, text)
		}
		rows := stickerRows(im, key.size, key.colors, ground)
		return func() { one.rows = rows }
	}
	if canvas.Graphics() {
		ground = nil
	} else if ground == nil {
		return failed(errNoGround)
	}
	size := image.Pt(key.size.X*key.cell.X, key.size.Y*key.cell.Y)
	im, err := a.stickers.still(ctx, media, data, size, key.step)
	if err != nil {
		return failed(err)
	}
	if media.TextColor {
		tint(im, text)
	}
	graphic, err := canvas.Upload(onGround(im, size, ground), key.size)
	if err != nil {
		return failed(err)
	}
	return p.show(canvas, key, one, graphic)
}

// stickerRows is blockRows for a sticker: the cells it shows nothing in are
// left as they are, and with no ground told, for which black stands, those it
// shows little in too.
func stickerRows(im *image.RGBA, size image.Point, colors int, ground color.Color) []line {
	rows := blockRows(onGround(im, im.Rect.Size(), ground), size, colors)
	w, h := im.Rect.Dx(), im.Rect.Dy()
	for y := range rows {
		for x := range rows[y] {
			at := image.Rect(x*w/size.X, y*h/size.Y, (x+1)*w/size.X, (y+1)*h/size.Y)
			shown := visible(im, at.Add(im.Rect.Min))
			if shown == 0 || ground == nil && 2*shown < at.Dx()*at.Dy() {
				rows[y][x] = span{" ", plain}
			}
		}
	}
	return rows
}

// visible is how many pixels there are to see of a part of im.
func visible(im *image.RGBA, part image.Rectangle) (n int) {
	part = part.Intersect(im.Rect)
	for y := part.Min.Y; y < part.Max.Y; y++ {
		for x := part.Min.X; x < part.Max.X; x++ {
			if im.Pix[im.PixOffset(x, y)+3] > 0x20 {
				n++
			}
		}
	}
	return n
}

// decode has a GIF or a sticker ready to be decoded until release.
func (a *App) decode(s filmSource) (open openFilm, release func(), err error) {
	if s.sticker == nil {
		return a.films.source(s)
	}
	return func(ctx context.Context, at time.Duration) (film, error) {
		return a.stickers.film(ctx, s, int(at/motionStep))
	}, func() {}, nil
}

// stickerFilm is a sticker that plays.
type stickerFilm struct {
	s    *stickers
	clip *clip
	size image.Point
	// tint is the color it is given, nil for its own.
	tint color.Color
	// at is the step of the next frame, of so many.
	at, steps int
}

// film opens the sticker of a source from a step on.
func (s *stickers) film(ctx context.Context, of filmSource, at int) (film, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.open(ctx, of.sticker, of.data, of.size)
	if err != nil {
		return nil, err
	}
	if c.long <= 0 {
		c.close()
		return nil, errors.New("no frames")
	}
	s.playing++
	f := &stickerFilm{s: s, clip: c, size: of.size, at: at, steps: c.steps()}
	if of.sticker.TextColor {
		f.tint = of.text
	}
	return f, nil
}

func (f *stickerFilm) next(context.Context) (image.Image, error) {
	if f.at >= f.steps {
		return nil, io.EOF
	}
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	im, err := f.clip.step(f.at)
	if err != nil {
		return nil, err
	}
	f.at++
	if f.tint != nil {
		tint(im, f.tint)
	}
	return within(im, f.size), nil
}

func (f *stickerFilm) close() {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	f.clip.close()
	if f.s.playing--; f.s.playing == 0 {
		// The timer may have found it playing.
		f.s.idle.Reset(stickerIdle)
	}
}
