// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/stills"
	"komarugram/internal/terminal"
	"komarugram/pkg/lottie"
	"komarugram/pkg/resample"
	"komarugram/pkg/vp9"
)

// Custom emoji are pictures in the two cells an emoji takes, those that move by
// one frame until all are there (motion.go). Of characters nothing could be told at that size: a terminal
// that shows no pixels has the ordinary emoji Telegram sends for each, and so
// has any until the picture is there.

// emojiCells is the room of one.
var emojiCells = image.Pt(2, 1)

// emojiToken stands in a text for a custom emoji whose ordinary one is not as
// wide as its room is.
const emojiToken = "🙂"

// emojiAt is a custom emoji in a text of markText's, from a byte of it to
// another, and the words it stands for.
type emojiAt struct {
	from, to int
	id       int64
	words    string
}

// emojiSource finds custom emoji.
type emojiSource interface {
	CustomEmoji(ctx context.Context, id int64) (model.Message, error)
}

// drawsEmoji reports whether custom emoji are drawn. By sixels a picture has
// nothing transparent: the terminal must have told what is behind the text.
func (a *App) drawsEmoji() bool {
	p := &a.pictures
	if _, ok := storeAs[emojiSource](a); !ok || p.canvas == nil {
		return false
	}
	_, ground := p.canvas.TextColors()
	return !p.still || ground != nil
}

// emoji is the picture of custom emoji id, on its way at first. One that moves
// shows still until all its frames are there.
func (a *App) emoji(id int64) *picture {
	if !a.movesEmoji() {
		return a.emojiPicture(id, false)
	}
	if one := a.pictures.kept[a.emojiKey(id, true)]; one != nil && one.rows != nil {
		return a.emojiPicture(id, true)
	}
	one := a.emojiPicture(id, false)
	if one.moves {
		a.emojiPicture(id, true)
	}
	return one
}

func (a *App) emojiKey(id int64, moving bool) pictureKey {
	key := pictureKey{media: fmt.Sprintf("emoji/%d", id), size: emojiCells, cell: a.pictures.cell}
	if moving {
		key.media += "/moving"
	}
	return key
}

// emojiPicture is the picture of custom emoji id, all its frames with moving
// set.
func (a *App) emojiPicture(id int64, moving bool) *picture {
	p, key := &a.pictures, a.emojiKey(id, moving)
	one, fresh := p.keep(key)
	if !fresh {
		return one
	}
	source, _ := storeAs[emojiSource](a)
	store, ctx, canvas := a.session.Store, a.ctx, p.canvas
	text, ground := p.textColor(), p.ground
	if !p.still {
		ground = nil
	}
	failed := func(err error) { one.err = err }
	a.do("draw a custom emoji", failed, func() func() {
		ctx, cancel := context.WithTimeout(ctx, pictureTimeout)
		defer cancel()
		// The store asks Telegram for those of a moment together: none waits
		// for another here.
		m, err := source.CustomEmoji(ctx, id)
		if err == nil && m.Media == nil {
			err = errors.New("no custom emoji")
		}
		var data []byte
		if err == nil {
			data, err = store.Media(ctx, m)
		}
		if err != nil {
			return func() { failed(err) }
		}
		size := image.Pt(emojiCells.X*key.cell.X, emojiCells.Y*key.cell.Y)
		drawn := func(im *image.RGBA) image.Image {
			if m.Media.TextColor {
				tint(im, text)
			}
			return onGround(im, size, ground)
		}
		var graphic *terminal.Graphic
		if moving {
			var strip *image.RGBA
			var frames int
			if strip, frames, err = a.stickers.strip(ctx, m.Media, data, size, drawn); err == nil {
				graphic, err = canvas.UploadFrames(strip, frames, key.size)
			}
		} else {
			var im *image.RGBA
			if im, err = a.stickers.still(ctx, m.Media, data, image.Pt(min(size.X, size.Y), min(size.X, size.Y)), 0); err == nil {
				graphic, err = canvas.Upload(drawn(im), key.size)
			}
		}
		if err != nil {
			return func() { failed(err) }
		}
		show := p.show(canvas, key, one, graphic)
		return func() {
			one.moves = movingSticker(m.Media)
			show()
		}
	})
	return one
}

// tint gives what im shows the color c.
func tint(im *image.RGBA, c color.Color) {
	r, g, b, _ := c.RGBA()
	for i := 0; i < len(im.Pix); i += 4 {
		alpha := uint32(im.Pix[i+3])
		for j, v := range [3]uint32{r, g, b} {
			im.Pix[i+j] = uint8(v >> 8 * alpha / 0xff)
		}
	}
}

// onGround is im in the middle of a picture of size, over ground, or over
// nothing when it is nil.
func onGround(im *image.RGBA, size image.Point, ground color.Color) image.Image {
	out := image.NewRGBA(image.Rectangle{Max: size})
	if ground != nil {
		draw.Draw(out, out.Rect, image.NewUniform(ground), image.Point{}, draw.Src)
	}
	in := im.Rect.Sub(im.Rect.Min).Add(size.Sub(im.Rect.Size()).Div(2))
	draw.Draw(out, in, im, im.Rect.Min, draw.Over)
	return out
}

// emojiSpans are the cells of a custom emoji in a text of style.
func (a *App) emojiSpans(e emojiAt, style tcell.Style) line {
	return emojiCell(e, style, a.emoji(e.id))
}

// emojiCell are the cells of e by the picture there is of it.
func emojiCell(e emojiAt, style tcell.Style, p *picture) line {
	words := e.words
	if w := terminal.Width(words); w < emojiCells.X {
		words += repeat(" ", emojiCells.X-w)
	} else if w > emojiCells.X {
		words = emojiToken
	}
	plain := styled(words, style)
	if p.rows == nil {
		return plain
	}
	p.graphic.Over(func(column, _ int) (string, tcell.Style) {
		// A wide character has the cell after it too.
		if column == 0 {
			return words, style
		}
		return " ", style
	})
	return p.rows[0]
}

// A text of one line goes through others that cut it and put more about it, as
// the last message of a chat does, and where in it an emoji is would be lost. So
// there an emoji is two characters of its own: the first tells which one, and
// the second takes the other cell.
const (
	firstEmojiMark, lastEmojiMark = '\U0010f000', '\U0010fffd'
	emojiMarkEnd                  = '\U0010eeeb'
)

// isEmojiMark reports whether r is of an emoji in a text of one line.
func isEmojiMark(r rune) bool {
	return r >= firstEmojiMark && r <= lastEmojiMark || r == emojiMarkEnd
}

// oneLine is text on one line, with what is under its spoilers covered, and its
// custom emoji for emojiLine to draw.
func (a *App) oneLine(text string, entities []model.Entity) string {
	if !a.drawsEmoji() || !slices.ContainsFunc(entities, func(e model.Entity) bool { return e.Kind == model.EntityEmoji }) {
		return terminal.CleanLine(maskSpoilers(text, entities))
	}
	said, in := markText(text, entities, coverAll, true)
	var b strings.Builder
	at := 0
	for _, e := range in.emoji {
		b.WriteString(said[at:e.from])
		b.WriteString(a.emojiMark(e))
		at = e.to
	}
	b.WriteString(said[at:])
	return terminal.CleanLine(b.String())
}

// emojiMark is e in a text of one line; its words when there are more emoji
// than marks.
func (a *App) emojiMark(e emojiAt) string {
	i := slices.IndexFunc(a.marked, func(m emojiAt) bool { return m.id == e.id && m.words == e.words })
	if i < 0 {
		if i = len(a.marked); i > lastEmojiMark-firstEmojiMark {
			return e.words
		}
		a.marked = append(a.marked, e)
	}
	return string([]rune{firstEmojiMark + rune(i), emojiMarkEnd})
}

// emojiLine is row, a part of a text of one line, in style, its emoji drawn and
// its spoilers filled. Half of an emoji, which the cut of the text left, is
// nothing.
func (a *App) emojiLine(row string, style tcell.Style) line {
	var out line
	for row != "" {
		at := strings.IndexFunc(row, isEmojiMark)
		if at < 0 {
			return append(out, filled(row, style)...)
		}
		if at > 0 {
			out = append(out, filled(row[:at], style)...)
		}
		mark, size := utf8.DecodeRuneInString(row[at:])
		row = row[at+size:]
		rest, whole := strings.CutPrefix(row, string(emojiMarkEnd))
		if i := int(mark - firstEmojiMark); whole && mark != emojiMarkEnd && i < len(a.marked) {
			row = rest
			out = append(out, a.emojiSpans(a.marked[i], style)...)
			continue
		}
		out = append(out, span{" ", style})
	}
	return out
}

// stickerIdle is how long the decoders of stickers are kept: they are made at
// some cost, and hold memory of their own.
const stickerIdle = 30 * time.Second

// stickers decode the frames of stickers, one sticker at a time.
type stickers struct {
	mu     sync.Mutex
	lottie *lottie.Runtime
	vp9    *vp9.Runtime
	idle   *time.Timer
	// playing is how many films of theirs are open.
	playing int
	// strips has those of all frames wait for one another before mu: a still
	// waits for one of them at most.
	strips sync.Mutex
}

// movingSticker reports whether media has more than one frame.
func movingSticker(media *model.MessageMedia) bool {
	return media.MIMEType == "application/x-tgsticker" || media.MIMEType == "video/webm"
}

// clip is a sticker that moves, open.
type clip struct {
	// long is how long it takes, and frame its picture at a time, which holds
	// until the next.
	long  time.Duration
	frame func(at time.Duration) (*image.RGBA, error)
	close func()
}

// open has a sticker that moves ready to be drawn in box, with mu held.
func (s *stickers) open(ctx context.Context, media *model.MessageMedia, data []byte, box image.Point) (*clip, error) {
	if s.idle != nil {
		s.idle.Stop()
	}
	s.idle = time.AfterFunc(stickerIdle, s.close)
	if media.MIMEType == "application/x-tgsticker" {
		if s.lottie == nil {
			rt, err := lottie.NewRuntime(ctx)
			if err != nil {
				return nil, err
			}
			s.lottie = rt
		}
		a, err := s.lottie.Open(ctx, media.ID, data, min(box.X, box.Y))
		if err != nil {
			return nil, err
		}
		return &clip{
			long: time.Duration(float64(a.FrameCount) / max(a.FPS, 1) * float64(time.Second)),
			frame: func(at time.Duration) (*image.RGBA, error) {
				im, _, err := a.FrameAt(ctx, at)
				return im, err
			},
			close: func() { a.Close(context.Background()) },
		}, nil
	}
	if s.vp9 == nil {
		rt, err := vp9.NewRuntime(ctx)
		if err != nil {
			return nil, err
		}
		s.vp9 = rt
	}
	v, err := s.vp9.OpenSticker(ctx, media.ID, data)
	if err != nil {
		return nil, err
	}
	size := resample.Fit(v.Size.X, v.Size.Y, box, false)
	return &clip{
		long:  time.Duration(v.FrameCount()) * v.File.FrameDuration,
		frame: func(at time.Duration) (*image.RGBA, error) { return v.FrameSized(ctx, at, size) },
		close: func() { v.Close(context.Background()) },
	}, nil
}

// still is a sticker by its frame at a step, for 0 the first that shows
// something, as large as fits in box.
func (s *stickers) still(ctx context.Context, media *model.MessageMedia, data []byte, box image.Point, step int) (*image.RGBA, error) {
	if !movingSticker(media) {
		return stills.Decode(ctx, data, func(w, h int) image.Point { return resample.Fit(w, h, box, false) })
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.open(ctx, media, data, box)
	if err != nil {
		return nil, err
	}
	defer c.close()
	// The decoder draws the next one in the same pixels.
	own := func(im *image.RGBA) *image.RGBA {
		return &image.RGBA{Pix: append([]uint8(nil), im.Pix...), Stride: im.Stride, Rect: im.Rect}
	}
	if step > 0 {
		im, err := c.step(min(step, c.steps()-1))
		if err != nil {
			return nil, err
		}
		return own(im), nil
	}
	const parts = 4
	for part := range parts {
		im, err := c.frame(c.long * time.Duration(part) / parts)
		if err != nil {
			return nil, err
		}
		if shows(im) || part == parts-1 {
			return own(im), nil
		}
	}
	return nil, errors.New("no frame")
}

// shows reports whether there is anything to see of im: some stickers begin
// with nothing.
func shows(im *image.RGBA) bool {
	for i := 3; i < len(im.Pix); i += 4 {
		if im.Pix[i] > 0x20 {
			return true
		}
	}
	return false
}

// close lets go of the decoders, until the next sticker, unless one plays.
func (s *stickers) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.playing > 0 {
		return
	}
	if s.lottie != nil {
		s.lottie.Close(context.Background())
	}
	if s.vp9 != nil {
		s.vp9.Close(context.Background())
	}
	s.lottie, s.vp9 = nil, nil
}
