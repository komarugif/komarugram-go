// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"math"
	"slices"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/pkg/audio"
)

// Music goes from one track to the next smoothly, as the player's settings
// choose, apart for the queue going on by itself and for a track skipped or
// picked while another plays. A transition has a fade and an overlap:
//
//   - The queue goes on: the track fades out over the fade before its end,
//     and the next starts the overlap before that end, fading in over the
//     fade (audioPlayer.fade, overlap).
//   - The user moves on: the track left ends as if its end were
//     max(fade, overlap) from the moment, fading out over the fade before
//     it; the next starts the overlap before that end, max(0, fade-overlap)
//     after the moment, fading in over the fade (manualFade, manualOverlap).
//     A fade alone fades one out and then the other in; both equal are a
//     crossfade; none is a cut, as before.
//
// Voice and video messages are never faded: they are speech, and a fade
// would eat their first words.
//
// The fades are worked out on the samples as the output reads them
// (audioFade.shape), by where they are in the track: they keep to the
// track through a seek, a change of speed and the output's buffering,
// which a volume moved on a clock would not.

// fadeDeadline is the longest a track left fading is kept, should it not
// end: the longest fade and overlap the settings allow, and some.
const fadeDeadline = 25 * time.Second

// audioFade is how a music track's sound is shaped: in over its first in
// samples, out over the last out of total; left for another track
// (leaving), it ends leaveLeft frames from then, fading out over the last
// leaveFade of them. delay frames of silence come before it starts, while
// the track left fades out. An audioSource's mu guards it.
type audioFade struct {
	in, out, total       int64
	leaving              bool
	leaveLeft, leaveFade int64
	delay                int64
}

// shapes reports whether f changes the sound at all.
func (f *audioFade) shapes() bool { return f.in > 0 || f.out > 0 && f.total > 0 || f.leaving }

// over reports whether the track faded out for good after it was left.
func (f *audioFade) over() bool { return f.leaving && f.leaveLeft <= 0 }

// shape scales pcm, read from source samples from to to, by the fades, on
// a curve of equal power, so that a track fading out and one fading in
// together keep the loudness.
func (f *audioFade) shape(pcm []audio.Frame, from, to int64) {
	n := int64(len(pcm))
	for i := range pcm {
		pos := from
		if n > 1 {
			pos = from + (to-from)*int64(i)/n
		}
		gain := 1.0
		if f.in > 0 && pos < f.in {
			gain = equalPower(float64(pos) / float64(f.in))
		}
		if f.out > 0 && f.total > 0 && f.total-pos < f.out {
			gain = min(gain, equalPower(float64(f.total-pos)/float64(f.out)))
		}
		if f.leaving {
			if f.leaveLeft <= 0 {
				gain = 0
			} else if f.leaveLeft < f.leaveFade {
				gain *= equalPower(float64(f.leaveLeft) / float64(f.leaveFade))
			}
			f.leaveLeft = max(0, f.leaveLeft-1)
		}
		if gain < 1 {
			pcm[i][0] = int16(float64(pcm[i][0]) * gain)
			pcm[i][1] = int16(float64(pcm[i][1]) * gain)
		}
	}
}

// equalPower is the gain of a fade at t, from 0, silent, to 1, as loud as
// it is.
func equalPower(t float64) float64 {
	return math.Sin(min(max(t, 0), 1) * math.Pi / 2)
}

// samplesOf is d of sound at the output's rate.
func samplesOf(d time.Duration) int64 { return int64(d.Seconds() * audio.Rate) }

// setFade makes the track fade in over in samples at its start and out over
// out at the end of its total.
func (s *audioSource) setFade(in, out, total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fade.in, s.fade.out, s.fade.total = in, out, total
}

// setFadeOut changes how long the track fades out at its end.
func (s *audioSource) setFadeOut(out int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fade.out = out
}

// leave ends the track end frames from now, fading out over the last fade
// of them.
func (s *audioSource) leave(end, fade int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	end = max(end, 1)
	s.fade.leaving, s.fade.leaveLeft, s.fade.leaveFade = true, end, min(max(fade, 0), end)
}

// setDelay puts frames of silence before the track starts.
func (s *audioSource) setDelay(frames int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fade.delay = max(frames, 0)
}

// fadingTrack is a music track that plays on, fading out, while the next
// one starts: it is closed, and its decoder and file freed, once it ended.
type fadingTrack struct {
	playback audioPlayback
	source   *audioSource
	release  func()
	work     *sync.WaitGroup
	once     sync.Once
}

// close stops the track and frees what it holds; the decoder is freed once
// what else reads it is done, off the caller's goroutine.
func (t *fadingTrack) close() {
	t.once.Do(func() {
		t.playback.Close()
		source, release, work := t.source, t.release, t.work
		go func() {
			defer crash.Recover("audio release", nil)
			if source != nil {
				source.close()
			}
			if work != nil {
				work.Wait()
			}
			if release != nil {
				release()
			}
		}()
	})
}

// detachLocked leaves what plays to play on as a fading track, which is
// freed once it ended: end from now, fading out over the last fade of it,
// or at its own end, fading out as its settings say, when end is 0. The
// player has nothing loaded after it; the key stays, for the transition
// that follows to name. v.mu is held.
func (v *audioPlayer) detachLocked(end, fade time.Duration) {
	if v.playback == nil {
		return
	}
	t := &fadingTrack{playback: v.playback, source: v.source, release: v.release, work: v.work}
	if v.cancel != nil {
		// Its watch, and its download ahead: what it still needs it reads
		// as it plays.
		v.cancel()
	}
	if end > 0 && t.source != nil {
		t.source.leave(samplesOf(end), samplesOf(fade))
	}
	v.lyricsFile = nil
	v.playback, v.source, v.release, v.work, v.cancel = nil, nil, nil, nil, nil
	v.fading = append(v.fading, t)
	go v.finishFading(t)
}

// finishFading closes t once it ended, or once it played too long.
func (v *audioPlayer) finishFading(t *fadingTrack) {
	defer crash.Recover("audio fade", func(*crash.Panic) { t.close() })
	deadline := time.Now().Add(fadeDeadline)
	for t.playback.Playing() && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	v.mu.Lock()
	v.fading = slices.DeleteFunc(v.fading, func(f *fadingTrack) bool { return f == t })
	v.mu.Unlock()
	t.close()
}

// skipDelayLocked drops the silence left before what plays starts: the
// track it waited for to fade out was stopped. v.mu is held.
func (v *audioPlayer) skipDelayLocked() {
	if v.source != nil {
		v.source.setDelay(0)
	}
}

// stopFadingLocked silences the tracks still fading out at once: what
// plays is paused or stopped, or a voice message starts. v.mu is held.
func (v *audioPlayer) stopFadingLocked() {
	fading := v.fading
	v.fading = nil
	for _, t := range fading {
		t.close()
	}
}

// setTransitions sets the fades and overlaps between music tracks.
func (v *audioPlayer) setTransitions(t preferences.Transitions) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.fade, v.overlap = max(t.Fade, 0), max(t.Overlap, 0)
	v.manualFade, v.manualOverlap = max(t.ManualFade, 0), max(t.ManualOverlap, 0)
	if v.source != nil && v.msg.Kind == model.MessageMusic {
		v.source.setFadeOut(samplesOf(v.fade))
	}
}

// overlapDue starts the next track when what plays is as near its end as
// the overlap: the two play together, the one fading out to its end. Not
// for a track repeated, nor the last of its queue, nor one shorter than
// twice the overlap.
func (v *audioPlayer) overlapDue(m model.Message, playback audioPlayback) {
	v.mu.Lock()
	q := v.music
	if v.key != m.Key || v.playback != playback || q == nil || v.overlap <= 0 || v.samples <= 0 ||
		q.repeat == repeatOne || !q.canStep(v.key, 1) || v.waitingForAudioLocked(1) || !playback.Playing() {
		v.mu.Unlock()
		return
	}
	// The overlap is heard in time; the track is measured in its samples,
	// which a faster speed plays sooner.
	overlap := int64(float64(samplesOf(v.overlap)) * v.tempoLocked())
	pos := playback.Position()
	if overlap > v.samples/2 || pos < overlap || v.samples-pos > overlap {
		v.mu.Unlock()
		return
	}
	v.detachLocked(0, 0)
	v.musicStepLocked(1, true)
}
