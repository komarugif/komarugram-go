// SPDX-License-Identifier: Unlicense OR MIT

package mediacodec

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"slices"
	"time"
)

// EncoderFormat is what to encode, and to what.
type EncoderFormat struct {
	// MIME is H264, VP8, AAC or Opus.
	MIME string
	// Width, Height and FrameRate are of a video.
	Width, Height, FrameRate int
	// Rate and Channels are of a sound of 16 bits a sample.
	Rate, Channels int
	// BitRate is in bits a second.
	BitRate int
	// Live is of a video that is sent as it is encoded: no more bits at one
	// time than at another, and a key frame when asked for alone (Tune).
	Live bool
}

// Packet is a sample encoded.
type Packet struct {
	Data []byte
	// At is when it shows or sounds, as Send was told.
	At time.Duration
	// Key is of a picture that needs none before it.
	Key bool
}

// encoder is an encoder of the system, driven as a decoder is.
type encoder interface {
	backend
	// takes is how the pictures sent are to lie in memory.
	takes() layout
	// headers are the codec's, where they did not come as samples.
	headers() []byte
	tune(bits int, key bool) error
}

// Encoder encodes a video or a sound. Its output is kept: what the client
// records is a minute long.
type Encoder struct {
	b       encoder
	config  []byte
	packets []Packet
	done    bool
	frame   []byte
	// stuck bounds a wait, less in tests.
	stuck time.Duration
}

// OpenEncoder starts an encoder, ErrUnsupported where the system has none.
func OpenEncoder(f EncoderFormat) (*Encoder, error) {
	b, err := openEncoder(f)
	if err != nil {
		return nil, err
	}
	return &Encoder{b: b, stuck: stuck}, nil
}

// Send sends the next samples of a sound, which start at at.
func (e *Encoder) Send(data []byte, at time.Duration) error { return e.send(data, at, false) }

// SendPicture sends the next picture, 4:2:0 and of the size the encoder was
// made for. It is copied.
func (e *Encoder) SendPicture(p *image.YCbCr, at time.Duration) error {
	l := e.b.takes()
	if size := p.Rect.Size(); size != image.Pt(l.width, l.height) || p.SubsampleRatio != image.YCbCrSubsampleRatio420 {
		return fmt.Errorf("mediacodec: a picture of %v for an encoder of %dx%d", size, l.width, l.height)
	}
	var err error
	if e.frame, err = l.put(e.frame, p); err != nil {
		return err
	}
	return e.send(e.frame, at, false)
}

func (e *Encoder) send(data []byte, at time.Duration, end bool) error {
	for start := time.Now(); ; {
		// An encoder with nowhere to put its output takes no more.
		if err := e.drain(0); err != nil {
			return err
		}
		index, err := e.b.input(poll)
		if err != nil {
			return err
		}
		if index >= 0 {
			return e.b.queue(index, data, at, end)
		}
		if time.Since(start) > e.stuck {
			return ErrStuck
		}
	}
}

// drain takes what is encoded, waiting for the first of it.
func (e *Encoder) drain(wait time.Duration) error {
	for !e.done {
		o, err := e.b.output(wait)
		if err != nil || o.index < 0 {
			return err
		}
		wait = 0
		if o.size > 0 {
			data, err := e.b.data(o)
			if err != nil {
				return err
			}
			if o.config {
				e.config = append(e.config, data...)
			} else {
				e.packets = append(e.packets, Packet{Data: slices.Clone(data), At: o.at, Key: o.key})
			}
		}
		e.done = o.end
		if err := e.b.release(o.index, false); err != nil {
			return err
		}
	}
	return nil
}

// Take returns what is encoded by now of a live video, waiting for the first
// of it.
func (e *Encoder) Take(wait time.Duration) ([]Packet, error) {
	if len(e.packets) == 0 {
		if err := e.drain(wait); err != nil {
			return nil, err
		}
	}
	out := e.packets
	e.packets = nil
	return out, nil
}

// Tune changes how many bits a second a live video has, 0 to leave them, and
// asks for a key frame. It is ErrUnsupported on Android 7.
func (e *Encoder) Tune(bits int, key bool) error { return e.b.tune(bits, key) }

// Finish ends the stream and returns all of it, and the codec's headers.
func (e *Encoder) Finish(ctx context.Context) (packets []Packet, config []byte, err error) {
	if err := e.send(nil, 0, true); err != nil {
		return nil, nil, err
	}
	for last, n := time.Now(), len(e.packets); !e.done; {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if err := e.drain(poll); err != nil {
			return nil, nil, err
		}
		if len(e.packets) > n {
			last, n = time.Now(), len(e.packets)
		}
		if time.Since(last) > e.stuck {
			return nil, nil, ErrStuck
		}
	}
	if len(e.packets) == 0 {
		return nil, nil, errors.New("mediacodec: the encoder put nothing out")
	}
	if len(e.config) == 0 {
		e.config = e.b.headers()
	}
	return e.packets, e.config, nil
}

// Close gives the encoder back to the system.
func (e *Encoder) Close() { e.b.close() }

// EncodeSound encodes pcm, units of unit samples a channel, which is what a
// packet of the codec holds: 1024 for AAC, 960 for the 20 ms of Opus. The last
// unit is filled up with silence, and pad samples of silence come after it,
// for what the encoder holds back.
func EncodeSound(ctx context.Context, f EncoderFormat, pcm []int16, unit, pad int) (packets []Packet, config []byte, err error) {
	e, err := OpenEncoder(f)
	if err != nil {
		return nil, nil, err
	}
	defer e.Close()
	return e.sound(ctx, f, pcm, unit, pad)
}

func (e *Encoder) sound(ctx context.Context, f EncoderFormat, pcm []int16, unit, pad int) ([]Packet, []byte, error) {
	step := unit * f.Channels
	buf := make([]byte, 2*step)
	for from := 0; from < len(pcm)+pad*f.Channels; from += step {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		clear(buf)
		if from < len(pcm) {
			for i, s := range pcm[from:min(from+step, len(pcm))] {
				binary.LittleEndian.PutUint16(buf[2*i:], uint16(s))
			}
		}
		if err := e.Send(buf, time.Duration(from/f.Channels)*time.Second/time.Duration(f.Rate)); err != nil {
			return nil, nil, err
		}
	}
	return e.Finish(ctx)
}

// put lays p out as l in buf, grown as needed: what copy reads.
func (l layout) put(buf []byte, p *image.YCbCr) ([]byte, error) {
	cw, ch := (l.width+1)/2, (l.height+1)/2
	if l.stride < l.width || l.rows < l.height || l.stride > 4*MaxSide || l.rows > 4*MaxSide {
		return nil, fmt.Errorf("mediacodec: an encoder of pictures laid out as %+v", l)
	}
	luma := l.stride * l.rows
	var stride, step, cb, cr int
	switch l.color {
	case colorI420:
		stride, step = (l.stride+1)/2, 1
		cb = luma
		cr = cb + stride*((l.rows+1)/2)
	case colorNV12:
		stride, step = l.stride, 2
		cb = luma
		cr = cb + 1
	default:
		return nil, unsupported("an encoder of color format %#x", l.color)
	}
	size := luma + 2*((l.stride+1)/2)*((l.rows+1)/2)
	if cap(buf) < size {
		buf = make([]byte, size)
	}
	buf = buf[:size]
	for y := range l.height {
		copy(buf[y*l.stride:], p.Y[y*p.YStride:][:l.width])
	}
	for y := range ch {
		b, r := p.Cb[y*p.CStride:][:cw], p.Cr[y*p.CStride:][:cw]
		at := y * stride
		if step == 1 {
			copy(buf[cb+at:], b)
			copy(buf[cr+at:], r)
			continue
		}
		row := buf[cb+at:][:2*cw]
		for x := range b {
			row[2*x], row[2*x+1] = b[x], r[x]
		}
	}
	return buf, nil
}
