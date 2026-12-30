// SPDX-License-Identifier: Unlicense OR MIT

// Package extplayer plays the files of messages in the external player the user
// chose (pkg/player), for the clients in windows and in a terminal alike.
package extplayer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/player"
)

// Source has the files of messages. One with a MediaStream too is read as it
// plays, and not whole.
type Source interface {
	Media(context.Context, model.Message) ([]byte, error)
}

// Driver runs one external player at a time, and serves it its file.
type Driver struct {
	source Source
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// mu guards what follows: whether a player runs, the message it plays, and
	// the player once it is open, for a timestamp to move it.
	mu      sync.Mutex
	playing bool
	played  model.MessageKey
	player  player.Player
	// handed stops serving the file handed to another app last (handOver).
	handed context.CancelFunc
}

// New returns a driver that plays what source has, until it is closed.
func New(source Source) *Driver {
	ctx, cancel := context.WithCancel(context.Background())
	return &Driver{source: source, ctx: ctx, cancel: cancel}
}

// Close closes the player, and waits for all that reads the source.
func (d *Driver) Close() {
	d.mu.Lock()
	d.cancel()
	d.mu.Unlock()
	d.wg.Wait()
}

// start runs work, unless the driver is closed. The caller holds mu, so that
// Close waits for all that began.
func (d *Driver) start(work func()) {
	if d.ctx.Err() == nil {
		d.wg.Go(work)
	}
}

// Playing is the message that plays, false for none.
func (d *Driver) Playing() (model.MessageKey, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.played, d.playing
}

// PlayFrom plays msg in the player of kind, the one at path or the one found
// when path is "", from start, a time from the start of the file; below 0, from
// the start, or, when msg plays already, from where it is. A message that plays
// already moves to start; another is not played while one is. report is told,
// from any goroutine, what fails.
func (d *Driver) PlayFrom(msg model.Message, kind player.Kind, path string, start time.Duration, report func(error)) {
	if player.HandsOver {
		d.handOver(msg, start, report, func(source string, media player.Media) error {
			return player.HandOver(kind, source, media)
		})
		return
	}
	d.mu.Lock()
	if d.playing {
		p, played := d.player, d.played
		d.mu.Unlock()
		if start >= 0 && p != nil && played == msg.Key {
			if err := p.SeekTo(start); err != nil {
				report(err)
			}
		}
		return
	}
	defer d.mu.Unlock()
	if d.ctx.Err() != nil {
		return
	}
	d.playing, d.played = true, msg.Key
	d.start(func() {
		defer func() {
			d.mu.Lock()
			d.playing, d.played, d.player = false, model.MessageKey{}, nil
			d.mu.Unlock()
		}()
		defer crash.Recover("external player", func(p *crash.Panic) { report(p) })

		stream, done, err := d.serve(d.ctx, msg, report)
		if err != nil {
			report(err)
			return
		}
		defer done()
		args := kind.PrivateArgs()
		if msg.Media != nil {
			args = append(args, kind.SizeArgs(msg.Media.Width, msg.Media.Height)...)
		}
		args = append(args, kind.StartArgs(start)...)
		p, err := player.Open(d.ctx, kind, path, stream.URL(), args...)
		if err != nil {
			report(err)
			return
		}
		defer p.Close()
		d.mu.Lock()
		d.player = p
		d.mu.Unlock()
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-d.ctx.Done():
				return
			case <-ticker.C:
				// A player that could not play the file says so, and may
				// keep its window open on nothing: the error is shown here.
				status := p.Status()
				if status.Err != nil {
					report(status.Err)
					return
				}
				if !status.Running {
					return
				}
			}
		}
	})
}

// serve publishes msg's file for a player, until done is called.
func (d *Driver) serve(ctx context.Context, msg model.Message, report func(error)) (stream *player.Stream, done func(), err error) {
	var reader io.ReaderAt
	var size int64
	release := func() {}
	if source, ok := d.source.(interface {
		MediaStream(context.Context, model.Message) (io.ReaderAt, int64, func(), error)
	}); ok {
		reader, size, release, err = source.MediaStream(ctx, msg)
	} else {
		var data []byte
		data, err = d.source.Media(ctx, msg)
		reader = bytes.NewReader(data)
		size = int64(len(data))
	}
	if err != nil {
		return nil, nil, err
	}
	stream, err = player.Serve("video", reportReader{reader, report}, size)
	if err != nil {
		release()
		return nil, nil, err
	}
	return stream, func() {
		stream.Close()
		release()
	}, nil
}

type reportReader struct {
	io.ReaderAt
	report func(error)
}

func (r reportReader) ReadAt(p []byte, off int64) (int, error) {
	n, e := r.ReaderAt.ReadAt(p, off)
	if e != nil && e != io.EOF && !errors.Is(e, context.Canceled) {
		r.report(e)
	}
	return n, e
}
