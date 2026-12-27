// SPDX-License-Identifier: Unlicense OR MIT

package mediacodec

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"sync/atomic"
	"time"

	"komarugram/pkg/planes"
)

// The color formats of pictures in memory that are read here: the two of
// every Android, and those Qualcomm's decoders lay out as the second.
const (
	colorI420      = 0x13
	colorNV12      = 0x15
	colorNV12Qcom  = 0x7fa30c00
	colorNV12Qcom2 = 0x7fa30c04
	// colorP010 is as colorNV12 with 10 bits a sample, in the top of 16.
	colorP010 = 0x36
)

// MaxSide bounds the pictures decoded.
const MaxSide = 4096

// layout is how a picture lies in an output buffer.
type layout struct {
	color int
	// width and height are of the picture shown, which starts at left, top.
	width, height, left, top int
	// stride is how far a row of luma is from the next, and rows how many
	// lie before the chroma.
	stride, rows int
}

// VideoFormat is a video to decode.
type VideoFormat struct {
	// MIME is H264, HEVC, MPEG4 or VP9.
	MIME          string
	Width, Height int
	// Config are the codec's headers, each as the bitstream has it.
	Config [][]byte
	// MaxSample is the size of the largest sample, 0 where it is not known.
	MaxSample int
	// gpu leaves the pictures in the GPU's memory, for surface.render.
	gpu bool
}

// Video decodes the pictures of a video.
type Video struct {
	s *stream
	// picture is the picture decoded last, copied out of the decoder's
	// memory: the decoder waits for each buffer it lends.
	picture image.YCbCr
	// surface has the picture instead, in the GPU's memory, where it is not
	// nil.
	surface surface
}

// OpenVideo starts a decoder for f, ErrUnsupported where the system has none.
func OpenVideo(f VideoFormat) (*Video, error) {
	if f.Width <= 0 || f.Height <= 0 || f.Width > MaxSide || f.Height > MaxSide {
		return nil, unsupported("a video of %dx%d", f.Width, f.Height)
	}
	var to surface
	if f.gpu {
		var err error
		if to, err = openSurface(f.Width, f.Height); err != nil {
			return nil, err
		}
	}
	b, err := open(format{mime: f.MIME, width: f.Width, height: f.Height, config: f.Config, maxInput: f.MaxSample, surface: to})
	if err != nil {
		if to != nil {
			to.close()
		}
		return nil, err
	}
	return &Video{s: newStream(b), surface: to}, nil
}

// Send sends the next sample, in decoding order, which shows at at. It is
// called when Receive asks for it.
func (v *Video) Send(sample []byte, at time.Duration) error { return v.s.send(sample, at, false) }

// End tells that every sample was sent.
func (v *Video) End() error { return v.s.send(nil, 0, true) }

// Receive is the next picture, in the order they show, good until the next
// call; ErrAgain when it needs a sample first, ErrEnd after the last.
func (v *Video) Receive() (*image.YCbCr, error) {
	picture, _, err := v.receive()
	return picture, err
}

// receive is Receive with when the picture shows. The picture is nil where
// the surface has it.
func (v *Video) receive() (*image.YCbCr, time.Duration, error) {
	o, err := v.s.next()
	if err != nil {
		return nil, 0, err
	}
	if v.surface != nil {
		if err := v.s.show(); err != nil {
			return nil, 0, err
		}
		if err := v.surface.take(min(taking, v.s.stuck)); err != nil {
			return nil, 0, err
		}
		return nil, o.at, nil
	}
	picture, err := v.read(o)
	return picture, o.at, err
}

// taking is how long a picture released to a surface may take to come there.
const taking = time.Second

// lagging is how long Decode waits for the picture of a sample.
const lagging = time.Second

// ErrLags is a decoder that puts no picture out until it has more samples.
var ErrLags = errors.New("mediacodec: the decoder waits for more samples")

// lags is set once a decoder did: it would for every other video.
var lags atomic.Bool

// OpenFrames is OpenVideo for the VP9 of a sticker, of width×height, whose
// frames are decoded one at a time (Decode); ErrUnsupported on a system
// whose decoder does not give them so.
func OpenFrames(width, height, maxSample int) (*Video, error) {
	if lags.Load() {
		return nil, unsupported("frames one at a time")
	}
	return OpenVideo(VideoFormat{MIME: VP9, Width: width, Height: height, MaxSample: maxSample})
}

// Decode is the picture of sample, for a codec whose every sample shows one
// at once, as VP9 in WebM; ErrLags where the decoder wants others first.
func (v *Video) Decode(sample []byte, at time.Duration) (*image.YCbCr, error) {
	if err := v.s.letGo(); err != nil {
		return nil, err
	}
	if err := v.s.send(sample, at, false); err != nil {
		return nil, err
	}
	for start := time.Now(); ; {
		o, err := v.s.b.output(poll)
		if err != nil {
			return nil, err
		}
		if o.index >= 0 {
			v.s.held = o.index
			if o.size > 0 {
				return v.read(o)
			}
			if err := v.s.letGo(); err != nil {
				return nil, err
			}
		}
		if time.Since(start) > min(lagging, v.s.stuck) {
			lags.Store(true)
			return nil, ErrLags
		}
	}
}

// DecodeLive sends the next sample of a live video and returns the latest
// picture the decoder has put out, nil while it has none: that may be of the
// sample before.
func (v *Video) DecodeLive(sample []byte, at time.Duration) (*image.YCbCr, error) {
	if err := v.s.letGo(); err != nil {
		return nil, err
	}
	if err := v.s.send(sample, at, false); err != nil {
		return nil, err
	}
	var latest *image.YCbCr
	for wait := 2 * poll; ; wait = 0 {
		o, err := v.s.b.output(wait)
		if err != nil || o.index < 0 {
			return latest, err
		}
		v.s.held = o.index
		if o.size > 0 {
			if latest, err = v.read(o); err != nil {
				return nil, err
			}
			copied := *latest
			copied.Y, copied.Cb, copied.Cr = slices.Clone(latest.Y), slices.Clone(latest.Cb), slices.Clone(latest.Cr)
			latest = &copied
		}
		if err := v.s.letGo(); err != nil {
			return nil, err
		}
	}
}

// read copies the picture in o.
func (v *Video) read(o output) (*image.YCbCr, error) {
	l, err := v.s.b.picture()
	if err != nil {
		return nil, err
	}
	data, err := v.s.b.data(o)
	if err != nil {
		return nil, err
	}
	if err := l.copy(&v.picture, data); err != nil {
		return nil, err
	}
	// The decoder has its buffer back before the picture is scaled.
	if err := v.s.letGo(); err != nil {
		return nil, err
	}
	return &v.picture, nil
}

// copy copies the picture that lies as l in data into dst.
func (l layout) copy(dst *image.YCbCr, data []byte) error {
	if l.width <= 0 || l.height <= 0 || l.width > MaxSide || l.height > MaxSide || l.left < 0 || l.top < 0 ||
		l.stride < l.left+l.width || l.stride > 4*MaxSide || l.rows < l.top+l.height || l.rows > 4*MaxSide {
		return fmt.Errorf("mediacodec: a picture laid out as %+v", l)
	}
	if l.color == colorP010 {
		return l.copyP010(dst, data)
	}
	cw, ch := (l.width+1)/2, (l.height+1)/2
	// The chroma starts after the rows of luma. An odd place of the picture
	// would lie between two samples of it: decoders cut at even ones.
	left, top := l.left/2, l.top/2
	var cb, cr, stride, step int
	switch l.color {
	case colorI420:
		stride, step = (l.stride+1)/2, 1
		cb = l.stride * l.rows
		cr = cb + stride*((l.rows+1)/2)
	case colorNV12, colorNV12Qcom, colorNV12Qcom2:
		stride, step = l.stride, 2
		cb = l.stride * l.rows
		cr = cb + 1
	default:
		return unsupported("pictures of color format %#x", l.color)
	}
	// The last row need not be there to its stride.
	end := max(l.stride*(l.top+l.height-1)+l.left+l.width, cr+stride*(top+ch-1)+step*(left+cw-1)+1)
	if step*(left+cw) > stride || end > len(data) {
		return fmt.Errorf("mediacodec: a picture laid out as %+v in %d bytes", l, len(data))
	}
	planes.Size(dst, l.width, l.height)
	for y := range l.height {
		copy(dst.Y[y*l.width:(y+1)*l.width], data[(l.top+y)*l.stride+l.left:])
	}
	for y := range ch {
		b, r := dst.Cb[y*cw:(y+1)*cw], dst.Cr[y*cw:(y+1)*cw]
		at := (top+y)*stride + step*left
		if step == 2 {
			planes.SplitUV(b, r, data[cb+at:cb+at+2*cw])
			continue
		}
		copy(b, data[cb+at:])
		copy(r, data[cr+at:])
	}
	return nil
}

// copyP010 is copy for pictures of 10 bits, of which it keeps the top 8: what
// shows them has no more. The stride is in bytes, as every row's is.
func (l layout) copyP010(dst *image.YCbCr, data []byte) error {
	cw, ch := (l.width+1)/2, (l.height+1)/2
	left, top := l.left/2, l.top/2
	chroma := l.stride * l.rows
	end := max(l.stride*(l.top+l.height-1)+2*(l.left+l.width), chroma+l.stride*(top+ch-1)+4*(left+cw))
	if max(2*(l.left+l.width), 4*(left+cw)) > l.stride || end > len(data) {
		return fmt.Errorf("mediacodec: a picture laid out as %+v in %d bytes", l, len(data))
	}
	planes.Size(dst, l.width, l.height)
	// In little endian the top byte is the second.
	for y := range l.height {
		row, from := dst.Y[y*l.width:(y+1)*l.width], data[(l.top+y)*l.stride+2*l.left:]
		from = from[:2*len(row)]
		for x := range row {
			row[x] = from[2*x+1]
		}
	}
	for y := range ch {
		b, r := dst.Cb[y*cw:(y+1)*cw], dst.Cr[y*cw:(y+1)*cw]
		from := data[chroma+(top+y)*l.stride+4*left:]
		from = from[:4*cw]
		for x := range b {
			b[x], r[x] = from[4*x+1], from[4*x+3]
		}
	}
	return nil
}

// Flush forgets every sample sent, to go on from a keyframe.
func (v *Video) Flush() error { return v.s.flush() }

// Close gives the decoder back to the system.
func (v *Video) Close() {
	// The decoder first: it draws on the surface.
	v.s.close()
	if v.surface != nil {
		v.surface.close()
		v.surface = nil
	}
}
