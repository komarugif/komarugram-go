// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"io"
	"math"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/pkg/audio"
)

// loudSource is endless sound at full scale, which tells the gain of each
// frame read.
type loudSource struct{ pos int64 }

func (s *loudSource) Read(pcm []audio.Frame) (int, error) {
	for i := range pcm {
		pcm[i] = audio.Frame{math.MaxInt16, math.MaxInt16}
	}
	s.pos += int64(len(pcm))
	return len(pcm), nil
}
func (s *loudSource) SeekSample(pos int64) error { s.pos = pos; return nil }
func (s *loudSource) Position() int64            { return s.pos }

func gainOf(f audio.Frame) float64 { return float64(f[0]) / math.MaxInt16 }

// A track fades in from silence at its start and out to silence at its end,
// as loud as it is between; left for another, it fades out from where it
// is, and ends.
func TestMusicFadesInAndOut(t *testing.T) {
	src := &loudSource{}
	s := &audioSource{reader: src}
	const in, out, total = 1000, 2000, 10000
	s.setFade(in, out, total)
	pcm := make([]audio.Frame, 100)
	read := func(at int64) float64 {
		t.Helper()
		_ = s.SeekSample(at)
		if _, err := s.Read(pcm); err != nil {
			t.Fatal(err)
		}
		return gainOf(pcm[0])
	}
	if g := read(0); g != 0 {
		t.Fatalf("the start is heard at %.2f", g)
	}
	if g := read(in / 2); math.Abs(g-math.Sqrt2/2) > 0.01 {
		t.Fatalf("halfway in at %.2f, not at equal power", g)
	}
	if g := read(total / 2); g < 0.999 {
		t.Fatalf("the middle at %.2f", g)
	}
	if g := read(total - out/2); math.Abs(g-math.Sqrt2/2) > 0.01 {
		t.Fatalf("halfway out at %.2f", g)
	}
	if g := read(total - 1); g > 0.01 {
		t.Fatalf("the end at %.2f", g)
	}

	_ = s.SeekSample(total / 2)
	s.leave(150, 150)
	if _, err := s.Read(pcm); err != nil || gainOf(pcm[0]) < 0.99 || gainOf(pcm[99]) > 0.9 {
		t.Fatalf("leaving: %.2f to %.2f, %v", gainOf(pcm[0]), gainOf(pcm[99]), err)
	}
	if _, err := s.Read(pcm); err != nil || gainOf(pcm[60]) != 0 {
		t.Fatalf("after the fade: %.2f, %v", gainOf(pcm[60]), err)
	}
	if _, err := s.Read(pcm); err != io.EOF {
		t.Fatalf("a track faded out for good reads on: %v", err)
	}

	// Started after a delay, while the track before fades out: silence,
	// and the track from its start after it.
	src = &loudSource{}
	s = &audioSource{reader: src}
	s.setDelay(150)
	if n, err := s.Read(pcm); n != 100 || err != nil || gainOf(pcm[0]) != 0 || src.pos != 0 {
		t.Fatalf("delayed: %d frames at %.2f, the track at %d, %v", n, gainOf(pcm[0]), src.pos, err)
	}
	if n, _ := s.Read(pcm); n != 50 || src.pos != 0 {
		t.Fatalf("the rest of the delay: %d frames, the track at %d", n, src.pos)
	}
	if n, _ := s.Read(pcm); n != 100 || src.pos != 100 || gainOf(pcm[0]) < 0.999 {
		t.Fatalf("after the delay: %d frames at %.2f, the track at %d", n, gainOf(pcm[0]), src.pos)
	}
}

// musicHarness plays the demo's playlist into silentPlaybacks, with the
// transitions given.
func musicHarness(t *testing.T, transitions preferences.Transitions) (*chatPage, func(int) *silentPlayback, []model.Message) {
	t.Helper()
	p, playedAt, _ := audioHarnessPage(t)
	profile, err := p.source.(model.SharedCollectionSource).SharedCollection(t.Context(), 2, model.SharedSavedMusic, "", 60)
	if err != nil || len(profile.Messages) < 3 {
		t.Fatal("demo playlist:", err)
	}
	p.audioList = func() []model.Message { return profile.Messages }
	p.audio.setTransitions(transitions)
	return p, playedAt, profile.Messages
}

func startedAt(t *testing.T, playedAt func(int) *silentPlayback, i int) *silentPlayback {
	t.Helper()
	waitAudio(t, "the track did not start", func() bool { s := playedAt(i); return s != nil && s.Playing() })
	return playedAt(i)
}

// The next track starts as the one that plays comes as near its end as the
// overlap, and the two play together: the one before is not cut, it fades
// out to its end, and is freed then. The next fades in.
func TestMusicOverlapsTheNextTrack(t *testing.T) {
	p, playedAt, songs := musicHarness(t, preferences.Transitions{Fade: 2 * time.Second, Overlap: 2 * time.Second})
	p.audio.toggle(p, songs[0], -1)
	first := startedAt(t, playedAt, 0)
	p.audio.mu.Lock()
	samples, fade := p.audio.samples, p.audio.source.fade
	p.audio.mu.Unlock()
	if fade.in != 0 || fade.out != samplesOf(2*time.Second) {
		t.Fatalf("a track played anew fades in over %d, out over %d", fade.in, fade.out)
	}
	_ = first.SeekSample(samples - samplesOf(time.Second))
	second := startedAt(t, playedAt, 1)
	if first.isClosed() || !first.Playing() {
		t.Fatal("the track before was cut, not left to fade out")
	}
	p.audio.mu.Lock()
	key, fade := p.audio.key, p.audio.source.fade
	p.audio.mu.Unlock()
	if key != songs[1].Key || fade.in != samplesOf(2*time.Second) {
		t.Fatalf("playing %v, fading in over %d", key, fade.in)
	}
	first.end()
	waitAudio(t, "the track that faded out was not freed", first.isClosed)
	if second.isClosed() {
		t.Fatal("the next track stopped with the one before")
	}
}

// sourceFade is how the track loaded now is shaped.
func sourceFade(p *chatPage) audioFade {
	p.audio.mu.Lock()
	source := p.audio.source
	p.audio.mu.Unlock()
	source.mu.Lock()
	defer source.mu.Unlock()
	return source.fade
}

// A track skipped while one plays goes as the manual transition says: the
// one left ends max(fade, overlap) from the skip, fading out over the fade
// before that end, and the next starts the overlap before it, fading in
// over the fade. With neither, it is cut, and the next starts at once.
func TestMusicSkipTransitions(t *testing.T) {
	for _, c := range []struct {
		name                          string
		fade, overlap                 time.Duration
		end, leaveFade, delay, fadeIn time.Duration
	}{
		{"fade alone: one out, then the other in", 2 * time.Second, 0, 2 * time.Second, 2 * time.Second, 2 * time.Second, 2 * time.Second},
		{"crossfade", 2 * time.Second, 2 * time.Second, 2 * time.Second, 2 * time.Second, 0, 2 * time.Second},
		{"overlap longer than the fade", time.Second, 3 * time.Second, 3 * time.Second, time.Second, 0, time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, playedAt, songs := musicHarness(t, preferences.Transitions{ManualFade: c.fade, ManualOverlap: c.overlap})
			p.audio.toggle(p, songs[0], -1)
			first := startedAt(t, playedAt, 0)
			p.audio.mu.Lock()
			left := p.audio.source
			p.audio.mu.Unlock()
			p.audio.skip(1)
			startedAt(t, playedAt, 1)
			left.mu.Lock()
			fade := left.fade
			left.mu.Unlock()
			if first.isClosed() || !fade.leaving || fade.leaveLeft != samplesOf(c.end) || fade.leaveFade != samplesOf(c.leaveFade) {
				t.Fatalf("the track left: closed %v, leaving %v, ends in %d, fades over %d", first.isClosed(), fade.leaving, fade.leaveLeft, fade.leaveFade)
			}
			next := sourceFade(p)
			if next.delay != samplesOf(c.delay) || next.in != samplesOf(c.fadeIn) {
				t.Fatalf("the next starts after %d, fades in over %d", next.delay, next.in)
			}
		})
	}
	t.Run("none: a cut", func(t *testing.T) {
		p, playedAt, songs := musicHarness(t, preferences.Transitions{Fade: 2 * time.Second, Overlap: 2 * time.Second})
		p.audio.toggle(p, songs[0], -1)
		first := startedAt(t, playedAt, 0)
		p.audio.skip(1)
		startedAt(t, playedAt, 1)
		if next := sourceFade(p); !first.isClosed() || next.delay != 0 || next.in != 0 {
			t.Fatalf("the track left closed %v; the next after %d, in over %d", first.isClosed(), next.delay, next.in)
		}
	})
}

// Voice messages are speech: they never fade, and music still fading out
// stops as one starts. Pausing stops it too.
func TestVoiceIsNotFaded(t *testing.T) {
	p, playedAt, songs := musicHarness(t, preferences.Transitions{ManualFade: 2 * time.Second, ManualOverlap: 2 * time.Second})
	p.audio.toggle(p, songs[0], -1)
	first := startedAt(t, playedAt, 0)
	p.audio.skip(1)
	startedAt(t, playedAt, 1)
	if first.isClosed() {
		t.Fatal("the track skipped did not fade out")
	}
	var voice model.Message
	for _, m := range p.source.History(2).Messages {
		if m.Kind == model.MessageVoice && m.Media != nil {
			voice = m
			break
		}
	}
	p.audio.toggle(p, voice, -1)
	startedAt(t, playedAt, 2)
	if !first.isClosed() {
		t.Fatal("music fading out is heard over a voice message")
	}
	p.audio.mu.Lock()
	shapes := p.audio.source.fade.shapes()
	p.audio.mu.Unlock()
	if shapes {
		t.Fatal("a voice message is faded")
	}

	p.audio.toggle(p, songs[0], -1)
	third := startedAt(t, playedAt, 3)
	p.audio.skip(1)
	startedAt(t, playedAt, 4)
	p.audio.pause()
	if !third.isClosed() {
		t.Fatal("a track fading out plays on through a pause")
	}
}
