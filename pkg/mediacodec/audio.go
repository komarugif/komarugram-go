// SPDX-License-Identifier: Unlicense OR MIT

package mediacodec

import (
	"fmt"
	"time"
)

// AudioFormat is a sound to decode.
type AudioFormat struct {
	MIME           string
	Rate, Channels int
	Config         []byte
	MaxSample      int
}

// Audio decodes a sound to samples of 16 bits. A decoder puts samples out
// some units after the one they are of.
type Audio struct {
	s *stream
	// Rate and Channels are of the samples Receive gave last: the decoder's,
	// which the file may tell otherwise.
	Rate, Channels int
	pcm            []byte
}

// OpenAudio starts a decoder for f, ErrUnsupported where the system has none.
func OpenAudio(f AudioFormat) (*Audio, error) {
	b, err := open(format{mime: f.MIME, rate: f.Rate, channels: f.Channels, config: [][]byte{f.Config}, maxInput: f.MaxSample})
	if err != nil {
		return nil, err
	}
	return &Audio{s: newStream(b)}, nil
}

// Send sends the next unit, which sounds at at.
func (a *Audio) Send(unit []byte, at time.Duration) error { return a.s.send(unit, at, false) }

// End tells that every unit was sent.
func (a *Audio) End() error { return a.s.send(nil, 0, true) }

// Receive is the next samples, the channels in turn, and when the first
// sounds, good until the next call; ErrAgain when it needs a unit first,
// ErrEnd after the last.
func (a *Audio) Receive() ([]byte, time.Duration, error) {
	o, err := a.s.next()
	if err != nil {
		return nil, 0, err
	}
	if a.Rate, a.Channels, err = a.s.b.sound(); err != nil {
		return nil, 0, err
	}
	if a.Rate <= 0 || a.Rate > 192000 || a.Channels < 1 || a.Channels > 8 {
		return nil, 0, fmt.Errorf("mediacodec: %d channels at %d Hz", a.Channels, a.Rate)
	}
	data, err := a.s.b.data(o)
	if err != nil {
		return nil, 0, err
	}
	a.pcm = append(a.pcm[:0], data...)
	return a.pcm, o.at, a.s.letGo()
}

// Flush forgets every unit sent, to go on from another.
func (a *Audio) Flush() error { return a.s.flush() }

// Close gives the decoder back to the system.
func (a *Audio) Close() { a.s.close() }
