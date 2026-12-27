// SPDX-License-Identifier: Unlicense OR MIT

// Package mediacodec decodes video and sound with the decoders of the
// system, and encodes what the client records (encoder.go): Android's
// MediaCodec, by the NDK. They run in a process of the
// system's, not the client's, so what a stranger's file does to one stays
// there. The device picks the decoder: a phone's is most often its
// hardware's, Waydroid has only Android's own in software.
//
// Nothing here is Android's but the calls (mediacodec_android.go), so that
// the rest is tested anywhere. The packages of the codecs (pkg/h264, pkg/vp9,
// pkg/aac) play with these decoders in place of their sandboxes, and go on
// in the sandbox when one fails.
package mediacodec

import (
	"errors"
	"fmt"
	"image"
	"time"
)

// The types of what is decoded, as Android names them.
const (
	H264  = "video/avc"
	HEVC  = "video/hevc"
	MPEG4 = "video/mp4v-es"
	VP9   = "video/x-vnd.on2.vp9"
	VP8   = "video/x-vnd.on2.vp8"
	AAC   = "audio/mp4a-latm"
	Opus  = "audio/opus"
)

var (
	// ErrAgain is a decoder asking for the next sample.
	ErrAgain = errors.New("mediacodec: needs samples")
	// ErrEnd is a decoder that put out everything it was sent, the end told.
	ErrEnd = errors.New("mediacodec: end of stream")
	// ErrUnsupported is what the system does not decode, or not now, every
	// decoder it has being in use.
	ErrUnsupported = errors.New("mediacodec: not decoded by the system")
	// ErrStuck is a decoder that neither takes samples nor puts anything
	// out.
	ErrStuck = errors.New("mediacodec: the decoder does not answer")
)

const (
	// poll is how long one wait for a buffer lasts.
	poll = 10 * time.Millisecond
	// stuck is how long a decoder may do nothing.
	stuck = 5 * time.Second
)

// format is what a decoder is made for.
type format struct {
	mime string
	// width and height are of a video.
	width, height int
	// rate and channels are of a sound.
	rate, channels int
	// config are its codec specific data, csd-0 and on.
	config [][]byte
	// maxInput is the size of the largest sample, 0 where it is not known.
	maxInput int
	// surface takes the pictures in the GPU's memory; nil for pictures in
	// the client's own.
	surface surface
}

// surface is where a decoder leaves its pictures for the GPU, one at a time.
type surface interface {
	// take waits for the picture released to it, which replaces the last.
	take(wait time.Duration) error
	// render scales the picture taken last into dst, an image at the origin,
	// and makes it RGBA.
	render(dst *image.RGBA) error
	close()
}

// backend is a decoder of the system. A wait of 0 does not wait.
type backend interface {
	// input is a free input buffer, -1 for none within wait.
	input(wait time.Duration) (int, error)
	// queue sends data, which shows at at, in input buffer index; end tells
	// that it is the last.
	queue(index int, data []byte, at time.Duration, end bool) error
	// output is what was decoded next, index -1 for nothing within wait.
	output(wait time.Duration) (output, error)
	// data is what lies in an output buffer, until it is released.
	data(o output) ([]byte, error)
	// release gives an output buffer back; with show its picture goes to the
	// surface the decoder was made with.
	release(index int, show bool) error
	// picture is how the pictures lie in the buffers put out now, and sound
	// what the samples in them are.
	picture() (layout, error)
	sound() (rate, channels int, err error)
	flush() error
	close()
}

// output is a buffer put out.
type output struct {
	index, offset, size int
	at                  time.Duration
	end                 bool
	// config and key are of an encoder: headers for the decoder, not a
	// sample, and a sample that needs none before it.
	config, key bool
}

// stream feeds a decoder and takes what it puts out. The decoder works on
// several samples at once, and puts nothing out until it has as many as it
// wants: next asks for samples as long as it takes any.
type stream struct {
	b backend
	// free is an input buffer to fill, held the output buffer read now;
	// -1 for none.
	free, held int
	// sent is set once the end was sent, done once it came out.
	sent, done bool
	// stuck bounds a wait, less in tests.
	stuck time.Duration
}

func newStream(b backend) *stream { return &stream{b: b, free: -1, held: -1, stuck: stuck} }

// next is the next buffer put out, held until the next call; ErrAgain when
// send is to be called, ErrEnd after the last.
func (s *stream) next() (output, error) {
	if err := s.letGo(); err != nil {
		return output{}, err
	}
	for start := time.Now(); ; {
		if s.done {
			return output{}, ErrEnd
		}
		if !s.sent && s.free < 0 {
			var err error
			if s.free, err = s.b.input(0); err != nil {
				return output{}, err
			}
		}
		// With room for a sample, what is ready is taken and nothing is
		// waited for.
		wait := poll
		if s.free >= 0 {
			wait = 0
		}
		o, err := s.b.output(wait)
		if err != nil {
			return output{}, err
		}
		if o.index >= 0 {
			s.held, s.done = o.index, o.end
			if o.size > 0 {
				return o, nil
			}
			if err := s.letGo(); err != nil {
				return output{}, err
			}
			continue
		}
		if s.free >= 0 {
			return output{}, ErrAgain
		}
		if time.Since(start) > s.stuck {
			return output{}, ErrStuck
		}
	}
}

// send sends a sample, or with end the end of the stream.
func (s *stream) send(data []byte, at time.Duration, end bool) error {
	if s.sent {
		return errors.New("mediacodec: a sample after the end")
	}
	for start := time.Now(); s.free < 0; {
		var err error
		if s.free, err = s.b.input(poll); err != nil {
			return err
		}
		if s.free < 0 && time.Since(start) > s.stuck {
			return ErrStuck
		}
	}
	index := s.free
	s.free = -1
	s.sent = end
	return s.b.queue(index, data, at, end)
}

// letGo gives the buffer read back.
func (s *stream) letGo() error {
	if s.held < 0 {
		return nil
	}
	index := s.held
	s.held = -1
	return s.b.release(index, false)
}

// show gives the buffer read back, its picture to the surface.
func (s *stream) show() error {
	index := s.held
	s.held = -1
	return s.b.release(index, true)
}

// flush forgets everything sent and not put out: every buffer is the
// decoder's again.
func (s *stream) flush() error {
	if err := s.letGo(); err != nil {
		return err
	}
	s.free, s.sent, s.done = -1, false, false
	return s.b.flush()
}

func (s *stream) close() {
	if s.b != nil {
		s.b.close()
		s.b = nil
	}
}

// turns lets one through at a time, those behind waiting for as long as they
// choose.
type turns chan struct{}

func newTurns() turns { return make(turns, 1) }

// enter waits for its turn, wait at most, and reports whether it came: leave
// ends it.
func (q turns) enter(wait time.Duration) bool {
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	select {
	case q <- struct{}{}:
		return true
	case <-timeout.C:
		return false
	}
}

func (q turns) leave() { <-q }

// Supported tells whether this system has decoders to ask.
const Supported = supported

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrUnsupported}, args...)...)
}
