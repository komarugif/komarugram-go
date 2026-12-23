// SPDX-License-Identifier: Unlicense OR MIT

package mediacodec

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	"komarugram/pkg/audio"
	"komarugram/pkg/mp4"
)

// preRoll is how many units are decoded before the one a seek lands in, as
// pkg/aac does: the transform and SBR lean on the unit before.
const preRoll = 2

// maxGap is how much silence, in samples, stands for what a decoder left out
// at a start.
const maxGap = 1 << 13

// Sound is the AAC sound of an MP4 file, read as stereo frames at the rate
// the decoder puts out, as aac.Decoder is: see audio.Resample.
type Sound struct {
	track *mp4.Audio
	audio *Audio
	rate  int64
	// starts[i] is where unit i starts, in samples at rate.
	starts []int64
	// pos is the next sample Read puts out, next the unit sent next. sought
	// is set until the first samples after a seek tell where they are.
	pos    int64
	next   int
	sought bool
	ready  []audio.Frame
	frames []audio.Frame
	unit   []byte
}

// OpenSound starts a decoder for the sound of the file of size bytes that
// file reads: its units are read as they play.
func OpenSound(file io.ReaderAt, size int64) (*Sound, error) {
	if !Supported {
		return nil, unsupported("no decoders of the system's here")
	}
	track, err := mp4.DemuxAudioAt(file, size)
	if err != nil {
		return nil, err
	}
	format := AudioFormat{MIME: AAC, Rate: int(track.Rate), Channels: track.Channels, Config: track.Config}
	for _, u := range track.Units {
		format.MaxSample = max(format.MaxSample, int(u.Size))
	}
	if format.MaxSample == 0 || format.MaxSample > 1<<20 {
		return nil, unsupported("an access unit of %d bytes", format.MaxSample)
	}
	a, err := OpenAudio(format)
	if err != nil {
		return nil, err
	}
	return startSound(track, a)
}

func startSound(track *mp4.Audio, a *Audio) (*Sound, error) {
	s := &Sound{track: track, audio: a}
	// What it puts out is known once a unit is decoded: SBR doubles the rate
	// the file states.
	if _, _, err := s.decode(); err != nil {
		a.Close()
		if errors.Is(err, ErrEnd) {
			err = unsupported("a sound of no samples")
		}
		return nil, err
	}
	s.rate = int64(a.Rate)
	scale := float64(s.rate) / float64(track.Timescale)
	s.starts = make([]int64, len(track.Starts))
	for i, start := range track.Starts {
		s.starts[i] = int64(float64(start) * scale)
	}
	if err := s.SeekSample(0); err != nil {
		a.Close()
		return nil, err
	}
	return s, nil
}

// decode is the next samples the decoder puts out and when they sound.
func (s *Sound) decode() ([]byte, time.Duration, error) {
	for {
		pcm, at, err := s.audio.Receive()
		if !errors.Is(err, ErrAgain) {
			return pcm, at, err
		}
		if s.next >= len(s.track.Units) {
			if err := s.audio.End(); err != nil {
				return nil, 0, err
			}
			continue
		}
		unit, err := s.track.Unit(s.next, s.unit)
		if err != nil {
			return nil, 0, err
		}
		s.unit = unit
		at = time.Duration(float64(s.track.Starts[s.next]) / float64(s.track.Timescale) * float64(time.Second))
		if err := s.audio.Send(unit, at); err != nil {
			return nil, 0, err
		}
		s.next++
	}
}

// Rate is the rate of the samples Read puts out.
func (s *Sound) Rate() int64 { return s.rate }

// Frames is how many samples the track plays, at Rate.
func (s *Sound) Frames() int64 { return s.starts[len(s.starts)-1] }

// Position is the next sample Read puts out.
func (s *Sound) Position() int64 { return s.pos }

// SeekSample moves to sample pos, decoding from a few units before it.
func (s *Sound) SeekSample(pos int64) error {
	pos = max(0, min(pos, s.Frames()))
	units := len(s.track.Units)
	k := sort.Search(units, func(i int) bool { return s.starts[i+1] > pos })
	if err := s.audio.Flush(); err != nil {
		return err
	}
	s.pos, s.next, s.ready, s.sought = pos, max(0, min(k, units-1)-preRoll), nil, true
	return nil
}

// Read fills out with the next frames, folded to stereo, and returns io.EOF
// at the end of the track.
func (s *Sound) Read(out []audio.Frame) (int, error) {
	n := 0
	for n < len(out) && s.pos < s.Frames() {
		if len(s.ready) == 0 {
			if err := s.fill(); errors.Is(err, ErrEnd) {
				break
			} else if err != nil {
				return n, err
			}
			continue
		}
		m := copy(out[n:], s.ready[:min(int64(len(s.ready)), s.Frames()-s.pos)])
		s.ready = s.ready[m:]
		s.pos += int64(m)
		n += m
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

// fill makes the next samples ready, those before a place sought dropped.
func (s *Sound) fill() error {
	pcm, at, err := s.decode()
	if err != nil {
		return err
	}
	if int64(s.audio.Rate) != s.rate {
		return fmt.Errorf("mediacodec: the sound goes from %d Hz to %d", s.rate, s.audio.Rate)
	}
	count := len(pcm) / (2 * s.audio.Channels)
	gap, skip := 0, 0
	if s.sought {
		// Only here do its times count: after, samples follow each other.
		start := (at.Microseconds()*s.rate + 500_000) / 1_000_000
		if start+int64(count) <= s.pos {
			return nil // All of it comes before.
		}
		gap = int(min(max(0, start-s.pos), maxGap))
		skip = int(max(0, s.pos-start))
		s.sought = false
	}
	if cap(s.frames) < gap+count {
		s.frames = make([]audio.Frame, gap+count)
	}
	s.frames = s.frames[:gap+count]
	clear(s.frames[:gap])
	audio.Downmix(s.frames[gap:], pcm, s.audio.Channels)
	s.ready = s.frames[skip:]
	return nil
}

// Close gives the decoder back to the system.
func (s *Sound) Close() error {
	s.audio.Close()
	return nil
}
