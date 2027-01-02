// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"image"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/internal/pagevideo"
	"komarugram/pkg/audio"
	"komarugram/pkg/mp4"
)

// pageRoundSide bounds the first still of a video message the page plays.
const pageRoundSide = 480

// pageRound is a video message that a <video> of the page plays, sound and
// all, in place of the decoders here: still is what it showed when its circle
// last moved.
type pageRound struct {
	timescale uint32
	clip      *pagevideo.Clip
	still     image.Image
}

// loadPageRound is the part of load that opens and plays the video message m,
// of data, in the page; pagevideo.ErrFormat when the page does not play it.
func (v *audioPlayer) loadPageRound(ctx context.Context, p *chatPage, m model.Message, data []byte, seek audioSeek, work *sync.WaitGroup) error {
	round := &pageRound{}
	clip, sound, err := pagevideo.OpenSound(ctx, data, m.Media.MIMEType, image.Pt(pageRoundSide, pageRoundSide), m.Media.Duration,
		func(im image.Image) { round.still = im }, func() { v.redraw(p) }, func(err error) { v.fail(ctx, m, p, 0, err) })
	if err != nil {
		return err
	}
	round.clip = clip
	if len(m.Media.RoundShapes) > 0 {
		if meta, err := mp4.ReadMeta(bytes.NewReader(data), int64(len(data))); err == nil {
			round.timescale = meta.Timescale
		}
	}
	samples := int64(sound.Length() * audio.Rate / time.Second)
	if seek != nil {
		if pos := seek(samples); pos > 0 {
			_ = sound.SeekSample(pos)
		}
	}
	var timed cloudView
	refused := ctx.Err() == nil && m.TimedMedia() && !timed.begin(p.source, m)
	v.mu.Lock()
	if ctx.Err() != nil || v.key != m.Key || refused {
		v.mu.Unlock()
		timed.close()
		sound.Close()
		clip.Close()
		if refused {
			return context.Canceled
		}
		return ctx.Err()
	}
	v.timed = timed
	v.loading, v.playback, v.samples, v.pageRound, v.stretch = false, sound, samples, round, sound
	sound.SetVolume(v.volume)
	sound.SetTempo(v.tempoLocked())
	sound.Resume()
	v.notifyMusicWindowLocked()
	v.mu.Unlock()
	if r, ok := p.source.(model.ContentReader); ok && m.MediaUnread && !m.Outgoing && !m.TimedMedia() && !m.Deleted {
		r.ReadContents(m)
	}
	work.Add(1)
	go func() {
		defer work.Done()
		defer crash.Recover("audio playback", func(e *crash.Panic) { v.fail(ctx, m, p, 0, e) })
		v.watch(ctx, m, sound)
	}()
	return nil
}
