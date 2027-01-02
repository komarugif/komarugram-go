// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"io"
	"sync"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/messenger/wasmmodule"
	"komarugram/internal/terminal"
	"komarugram/pkg/h264"
	"komarugram/pkg/player"
	"komarugram/pkg/video"
)

// GIFs play in place of their stills where the terminal keeps the pictures sent
// to it, by the clock of all that moves (motion.go). A frame weighs a hundred
// times what one of an emoji does, and Konsole takes five times as much of the
// processor to be sent the frames of one as to show those it has. So it is
// sent each once, and goes round them; only a GIF too long to be kept is sent
// anew as it plays.

const (
	// mostReel is how much the frames of a GIF the terminal keeps may take of
	// its memory, four bytes a pixel: twelve seconds of the largest among the
	// messages, with cells of a usual size. mostReels is that for all together:
	// kitty keeps 320 MB of pictures.
	mostReel, mostReels = 64 << 20, 192 << 20
	// reelRest is how long the decoder of a GIF that stands still is kept, and
	// reelDelay how long one is on the screen before it is decoded: a scroll
	// passes many.
	reelRest  = 3 * time.Second
	reelDelay = 200 * time.Millisecond
)

// reel is a GIF or a sticker that plays, of Run's goroutine.
type reel struct {
	// room is what its frames take of the terminal's memory, 0 for one that
	// passes, and whole is set once they are all there.
	room  int
	whole bool
	// graphic is what the terminal knows it by, nil for one that failed. held
	// is set while it stands still, and item is the sticker of a set it is of,
	// "" for one among the messages.
	graphic *terminal.Graphic
	held    bool
	item    string
}

// plays reports whether m is a GIF or a sticker that plays here: a GIF larger
// than a store gives whole is a video.
func (a *App) plays(m model.Message) bool {
	if m.Kind == model.MessageSticker {
		return m.Media != nil && movingSticker(m.Media) && a.movesStickers()
	}
	return m.Kind == model.MessageGIF && m.StoryOf == nil && m.Media.Whole() && a.movesGIFs()
}

// playing is drawn, or what of m plays once there is a frame of it.
func (a *App) playing(m model.Message, box image.Point, automatic bool) *picture {
	if !a.plays(m) {
		return a.drawn(m, box, automatic)
	}
	still := a.drawn(m, box, automatic)
	if still != nil && still.rows == nil && still.err == nil {
		// It comes before, and is there while the other loads.
		return still
	}
	whole := m
	if still == nil {
		// Telegram gives some no still. The GIF tells its size.
		media := *m.Media
		media.Thumbnail = m.Media
		whole.Media = &media
	}
	_, key, ok := a.pictures.keyOf(whole, box)
	if !ok {
		return still
	}
	key.media = m.Media.ID + "/moving"
	one := a.reel(m, key, automatic, 0)
	if one.rows == nil && still != nil {
		return still
	}
	return one
}

// reel is what of m plays, under key, put on its way at first, to show from a
// step on.
func (a *App) reel(m model.Message, key pictureKey, automatic bool, from int) *picture {
	p := &a.pictures
	if kept := p.kept[key]; kept != nil && !automatic && errors.Is(kept.err, model.ErrNotAutomatic) {
		// Now it is asked for.
		p.drop(key)
	}
	one, fresh := p.keep(key)
	if !fresh {
		return one
	}
	one.private = isTimed(m) || model.IsSecretDialog(m.Key.ChatID)
	size := image.Pt(key.size.X*key.cell.X, key.size.Y*key.cell.Y)
	frame := 4 * size.X * size.Y
	room := mostReel
	long := m.Media.Duration
	if m.Kind == model.MessageSticker {
		// Its frames tell how long it is, no longer than this.
		long = mostFrames * motionStep
	}
	if long > 0 {
		room = int(min(long/motionStep+1, mostReel)) * frame
	}
	if room > mostReel || !p.makeRoom(room) {
		// The frames before that step would never be shown.
		room, from = 0, 0
	}
	one.reel = &reel{room: room}
	ctx, cancel := context.WithCancel(a.ctx)
	one.free = cancel
	failed := func(err error) {
		if p.kept[key] == one && one.err == nil {
			if one.free != nil {
				one.free()
				one.free = nil
			}
			one.rows, one.err, one.reel.room = nil, err, 0
		}
	}
	graphic, err := p.canvas.OpenReel(key.size)
	if err != nil {
		failed(err)
		return one
	}
	one.reel.graphic = graphic
	canvas, store, text := p.canvas, a.shownStore(), p.textColor()
	one.free = func() {
		cancel()
		canvas.Free(graphic)
	}
	chosen := a.Preferences.Global()
	a.do("play a picture", failed, func() func() {
		select {
		case <-time.After(reelDelay):
		case <-ctx.Done():
			return nil
		}
		asked := ctx
		if automatic {
			asked = model.AutomaticDownload(ctx)
		}
		asked, done := context.WithTimeout(asked, pictureTimeout)
		data, err := store.Media(asked, m)
		done()
		if err != nil {
			return func() { failed(err) }
		}
		source := filmSource{data: data, size: size, media: image.Pt(m.Media.Width, m.Media.Height), ffmpeg: chosen.FFmpegPath}
		if m.Kind == model.MessageSticker {
			source.sticker, source.text = m.Media, text
		}
		source.sandbox = settingrules.AnimationDecoder().Current(chosen.AnimationPlayer, chosen.FFmpegPath) != "ffmpeg"
		open, release, err := a.film(source)
		if err != nil {
			return func() { failed(err) }
		}
		defer release()
		passes := room == 0
		if passes {
			canvas.PassReel(graphic)
		}
		showing := false
		show := func() {
			showing = true
			if from > 0 {
				canvas.SeekReel(graphic, from)
			}
			rows := graphicRows(graphic, key.size)
			a.later(func() {
				if p.kept[key] == one && one.err == nil {
					one.rows, one.graphic = rows, graphic
				}
			})
		}
		most := max(mostReel/frame, 1)
		for sent, at := 0, time.Duration(0); ; {
			whole, next, n, err := playReel(ctx, canvas, graphic, open, at, passes, max(most-sent, 1), func(n int) {
				if !showing && sent+n > from {
					show()
				}
			})
			sent += n
			switch {
			case ctx.Err() != nil:
				return nil
			case err != nil && sent == 0:
				return func() { failed(err) }
			case err != nil || whole && !passes:
				// One broken in the middle goes round what there is of it.
				canvas.EndReel(graphic)
				if !showing {
					show()
				}
				return func() {
					if one.reel.whole = true; one.reel.room > 0 {
						one.reel.room = sent * frame
					}
				}
			case !passes && sent >= most:
				// Longer than it said.
				passes = true
				canvas.PassReel(graphic)
				a.later(func() { one.reel.room = 0 })
			}
			at = next
		}
	})
	return one
}

// playReel sends the frames of a film from at on to the terminal. It returns at
// the film's end, with whole set, after most frames of one that is kept, or
// once one has stood still for a while, with where to go on from and how many
// frames it sent. each is called after each, with their number.
func playReel(ctx context.Context, canvas canvas, graphic *terminal.Graphic, open openFilm, at time.Duration, passes bool, most int, each func(sent int)) (whole bool, next time.Duration, sent int, err error) {
	// The decoder is not started for one that stands still.
	for room := false; !room; {
		if room, err = canvas.ReelRoom(ctx, graphic, time.Minute); err != nil {
			return false, at, 0, err
		}
	}
	film, err := open(ctx, at)
	if err != nil {
		return false, at, 0, err
	}
	defer film.close()
	for {
		if !passes && sent >= most {
			return false, at, sent, nil
		}
		if room, err := canvas.ReelRoom(ctx, graphic, reelRest); err != nil || !room {
			return false, at, sent, err
		}
		im, err := film.next(ctx)
		if errors.Is(err, io.EOF) {
			if at == 0 {
				return false, 0, sent, errors.New("no frames")
			}
			return true, 0, sent, nil
		}
		if err == nil {
			err = canvas.AddFrame(graphic, im)
		}
		if err != nil {
			return false, at, sent, err
		}
		sent++
		each(sent)
		at += motionStep
	}
}

// makeRoom lets go of GIFs not shown until there is room for one more in the
// terminal, and reports whether there is.
func (p *pictures) makeRoom(room int) bool {
	for {
		total := room
		var oldest pictureKey
		var old *picture
		for key, one := range p.kept {
			if one.reel == nil || one.reel.room == 0 {
				continue
			}
			total += one.reel.room
			if one.used <= p.before && (old == nil || one.used < old.used) {
				oldest, old = key, one
			}
		}
		if total <= mostReels {
			return true
		}
		if old == nil {
			return false
		}
		p.drop(oldest)
	}
}

// restReels lets go of the GIFs the frame drawn did not show, but for those the
// terminal has whole, which cost nothing.
func (p *pictures) restReels() {
	for key, one := range p.kept {
		if one.reel != nil && !one.reel.whole && one.used <= p.frame {
			p.drop(key)
		}
	}
}

// film gives the frames of a GIF, one for each step, and io.EOF after the last.
// A frame holds until the next.
type film interface {
	next(ctx context.Context) (image.Image, error)
	close()
}

// openFilm starts one from a time on.
type openFilm func(ctx context.Context, at time.Duration) (film, error)

// filmSource is a GIF or a sticker to be decoded as large as size is, but for its shape.
type filmSource struct {
	data        []byte
	size, media image.Point
	// sticker is set for one, whose decoders are its own, and text is the color
	// of one that has none.
	sticker *model.MessageMedia
	text    color.Color
	// sandbox has it decoded there, and not by the FFmpeg at a path.
	sandbox bool
	ffmpeg  string
}

// films decode GIFs, as the client with windows does: with an FFmpeg for each,
// or in a sandbox.
type films struct {
	mu   sync.Mutex
	avc  *h264.Runtime
	used int
	idle *time.Timer
}

// source has a GIF ready to be decoded until release.
func (f *films) source(s filmSource) (open openFilm, release func(), err error) {
	if s.sandbox {
		return func(ctx context.Context, at time.Duration) (film, error) { return f.openSandbox(ctx, s, at) }, func() {}, nil
	}
	// FFmpeg reads it from here: nothing goes to the disk.
	stream, err := player.Serve("animation", bytes.NewReader(s.data), int64(len(s.data)))
	if err != nil {
		return nil, nil, err
	}
	if s.media.X <= 0 || s.media.Y <= 0 {
		info, err := video.ProbeMedia(context.Background(), stream.URL(), s.ffmpeg)
		if err != nil {
			stream.Close()
			return nil, nil, err
		}
		s.media = image.Pt(info.Width, info.Height)
	}
	return func(_ context.Context, at time.Duration) (film, error) {
		frames, err := video.NewFrames(stream.URL(), s.ffmpeg, at, s.media, filling(s.media, s.size), float64(time.Second/motionStep))
		if err != nil {
			return nil, err
		}
		return &ffmpegFilm{frames: frames, size: s.size}, nil
	}, func() { stream.Close() }, nil
}

// ffmpegFilm is one an FFmpeg decodes.
type ffmpegFilm struct {
	frames *video.Frames
	size   image.Point
	last   *image.RGBA
}

func (f *ffmpegFilm) next(context.Context) (image.Image, error) {
	f.frames.Release(f.last)
	im, _, err := f.frames.Next()
	if f.last = im; err != nil {
		return nil, err
	}
	return within(im, f.size), nil
}

func (f *ffmpegFilm) close() { f.frames.Close() }

// within is im, or im in the middle of nothing when it is smaller than size.
func within(im *image.RGBA, size image.Point) image.Image {
	if im.Rect.Size() == size {
		return im
	}
	return onGround(im, size, nil)
}

// sandboxFilm is one decoded in the sandbox.
type sandboxFilm struct {
	v       *h264.Video
	size    image.Point
	picture *image.RGBA
	// shown is the picture of the video decoded last, below 0 for none, and at
	// the time of the next frame.
	shown   int
	at      time.Duration
	release func()
}

func (f *films) openSandbox(ctx context.Context, s filmSource, at time.Duration) (film, error) {
	rt, release, err := f.decoder(ctx)
	if err != nil {
		return nil, err
	}
	v, err := rt.OpenVideo(ctx, s.data)
	if err != nil {
		release()
		return nil, err
	}
	out := &sandboxFilm{v: v, size: s.size, picture: image.NewRGBA(image.Rectangle{Max: filling(v.Size(), s.size)}), shown: -1, at: at, release: release}
	if at > 0 && at < v.Duration() {
		if _, err := v.Seek(ctx, at); err != nil {
			out.close()
			return nil, err
		}
	}
	return out, nil
}

func (f *sandboxFilm) next(ctx context.Context) (image.Image, error) {
	if f.at >= f.v.Duration() {
		return nil, io.EOF
	}
	for f.shown < 0 || f.shown+1 < f.v.Pictures() && f.v.Time(f.shown+1) <= f.at {
		i, err := f.v.Next(ctx)
		if err != nil {
			return nil, err
		}
		f.shown = i
	}
	f.at += motionStep
	if f.v.PictureInto(f.picture) == nil {
		return nil, errors.New("no picture")
	}
	return within(f.picture, f.size), nil
}

func (f *sandboxFilm) close() {
	f.v.Close(context.Background())
	f.release()
}

// decoder is the sandbox's, kept for a while after the last release.
func (f *films) decoder(ctx context.Context) (*h264.Runtime, func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.avc == nil {
		module, err := wasmmodule.AVCDec.Load(ctx)
		if err != nil {
			return nil, nil, err
		}
		if f.avc, err = h264.NewRuntime(ctx, module); err != nil {
			f.avc = nil
			return nil, nil, err
		}
	}
	if f.idle != nil {
		f.idle.Stop()
	}
	f.used++
	return f.avc, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.used--; f.used == 0 {
			f.idle = time.AfterFunc(stickerIdle, f.close)
		}
	}, nil
}

// close lets go of the decoder, unless it is in use.
func (f *films) close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.avc != nil && f.used == 0 {
		f.avc.Close(context.Background())
		f.avc = nil
	}
}
