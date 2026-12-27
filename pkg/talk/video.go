// SPDX-License-Identifier: Unlicense OR MIT

package talk

import (
	"context"
	"errors"
	"image"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"

	"komarugram/internal/crash"
	"komarugram/pkg/camera"
	"komarugram/pkg/resample"
)

const (
	// mtu is the most of a frame in a packet, with room for all the headers
	// and a reflector's.
	mtu = 1100
	// maxLead is how many packets wait for the decoder.
	maxLead = 512
	// silentFor is how long a stream has to send nothing for another to be
	// shown: the other side's camera and screen are a stream each.
	silentFor = time.Second
	// Below smallBelow bits a second the pictures are sent at half the size,
	// and whole again above wholeAbove.
	smallBelow, wholeAbove = 160_000, 280_000
)

// pictureSize is what a camera is asked for.
var pictureSize = image.Pt(640, 480)

// VideoConfig is what the pictures of a call need. The functions are called
// from goroutines of the video's, each from one at a time.
type VideoConfig struct {
	// FFmpeg is the program that reads the camera where nothing else can.
	FFmpeg string
	// Bitrate is what to start with, in bits a second.
	Bitrate int
	Send    func(*rtp.Packet) error
	// AskKeyFrame asks the other side for a picture that needs none before.
	AskKeyFrame func()
	// Rotation is what a packet tells of how its picture is held, clockwise.
	Rotation func(*rtp.Packet) (degrees int, ok bool)
	// Picture takes the other side's pictures, and Own those of this side's
	// camera as its user expects to see them, nil once it is off.
	Picture, Own func(*image.RGBA)
	// Changed tells of a camera that was lost.
	Changed func()

	// cameras is a test's.
	cameras func(ctx context.Context, ffmpeg string) ([]camera.Source, error)
}

// Video is the pictures of one call, both ways.
type Video struct {
	cfg    VideoConfig
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	lead   chan *rtp.Packet
	began  time.Time

	mu sync.Mutex
	// stop ends the camera that is on, and filming is closed once it let go.
	stop    context.CancelFunc
	filming chan struct{}
	index   int
	count   int
	err     error
	bits    int
	tuned   bool // bits is new to the encoder
	key     bool // a key frame is wanted
	header  rtp.Header
}

// NewVideo starts the pictures' way in. The camera is off.
func NewVideo(cfg VideoConfig) *Video {
	if cfg.cameras == nil {
		cfg.cameras = camera.Sources
	}
	v := &Video{cfg: cfg, began: time.Now(), lead: make(chan *rtp.Packet, maxLead), bits: cfg.Bitrate, header: rtp.Header{Version: 2, SequenceNumber: uint16(rand.Uint32()), Timestamp: rand.Uint32()}}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	v.wg.Go(func() {
		defer crash.Recover("video of a call", nil)
		v.watch()
	})
	return v
}

// Receive takes a packet of the other side's pictures. One the decoder has no
// time for is dropped, as one lost.
func (v *Video) Receive(p *rtp.Packet) {
	select {
	case v.lead <- p:
	default:
	}
}

// watch decodes what comes.
func (v *Video) watch() {
	in := newFrames(v.cfg.Rotation)
	var dec videoDecoder
	defer func() {
		if dec != nil {
			dec.Close(context.Background())
		}
	}()
	var asked, heard time.Time
	var stream uint32
	ask := func(now time.Time) {
		if now.Sub(asked) > askAgain {
			asked = now
			v.cfg.AskKeyFrame()
		}
	}
	// A packet that is missing is given up on with none that follows, too.
	tick := time.NewTicker(lateVideo / 3)
	defer tick.Stop()
	for {
		var whole []frame
		now := time.Now()
		select {
		case <-v.ctx.Done():
			return
		case p := <-v.lead:
			if p.SSRC != stream {
				if now.Sub(heard) < silentFor {
					continue
				}
				stream, in = p.SSRC, newFrames(v.cfg.Rotation)
				if dec != nil {
					dec.Lose()
				}
			}
			heard = now
			whole = in.put(p, now)
		case <-tick.C:
			whole = in.take(now)
		}
		for i, f := range whole {
			if dec == nil {
				var err error
				if dec, err = openDecoder(v.ctx); err != nil {
					v.fail(err)
					return
				}
			}
			if f.lost {
				dec.Lose()
				ask(now)
				continue
			}
			picture, err := dec.Decode(v.ctx, f.data)
			if err != nil || dec.Waiting() {
				ask(now)
			}
			// Of several at once the last is shown.
			if picture != nil && i == len(whole)-1 {
				v.cfg.Picture(upright(picture, f.rotation))
			}
		}
	}
}

// upright is a picture turned clockwise by degrees, in RGB.
func upright(p *image.YCbCr, degrees int) *image.RGBA {
	out := image.NewRGBA(image.Rectangle{Max: p.Rect.Size()})
	resample.Convert(out, p, resample.Colors{Limited: true})
	return turned(out, degrees, false)
}

// turned is im turned clockwise by degrees, then as in a mirror if mirror is
// set.
func turned(im *image.RGBA, degrees int, mirror bool) *image.RGBA {
	degrees = (degrees%360 + 360) % 360
	if degrees == 0 && !mirror {
		return im
	}
	w, h := im.Rect.Dx(), im.Rect.Dy()
	size := image.Pt(w, h)
	if degrees%180 != 0 {
		size = image.Pt(h, w)
	}
	out := image.NewRGBA(image.Rectangle{Max: size})
	for y := range size.Y {
		row := out.Pix[y*out.Stride:]
		for x := range size.X {
			sx, sy := x, y
			if mirror {
				sx = size.X - 1 - x
			}
			switch degrees {
			case 90:
				sx, sy = sy, h-1-sx
			case 180:
				sx, sy = w-1-sx, h-1-sy
			case 270:
				sx, sy = w-1-sy, sx
			}
			copy(row[4*x:4*x+4], im.Pix[sy*im.Stride+4*sx:])
		}
	}
	return out
}

func (v *Video) fail(err error) {
	v.mu.Lock()
	v.err = err
	v.mu.Unlock()
	if v.cfg.Changed != nil {
		v.cfg.Changed()
	}
}

// Err is why the camera or the pictures ended by themselves, nil while they
// did not. Cameras is how many there are, once one was on.
func (v *Video) Err() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.err
}

func (v *Video) Cameras() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.count
}

// KeyFrame has the next picture sent need none before it.
func (v *Video) KeyFrame() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.key = true
}

// SetBitrate sets how many bits a second to send.
func (v *Video) SetBitrate(bits int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.bits, v.tuned = bits, true
}

// Camera turns the camera on or off.
func (v *Video) Camera(on bool) {
	v.mu.Lock()
	stop, filming := v.stop, v.filming
	v.stop = nil
	if v.ctx.Err() != nil {
		on = false
	}
	if stop != nil {
		stop()
	}
	if !on {
		v.mu.Unlock()
		return
	}
	var ctx context.Context
	ctx, v.stop = context.WithCancel(v.ctx)
	v.err = nil
	done := make(chan struct{})
	v.filming = done
	v.wg.Add(1)
	v.mu.Unlock()
	go func() {
		defer v.wg.Done()
		defer close(done)
		defer crash.Recover("camera of a call", func(p *crash.Panic) { v.fail(p) })
		// The one before lets go of the device first.
		if filming != nil {
			<-filming
		}
		err := v.film(ctx)
		if v.cfg.Own != nil {
			v.cfg.Own(nil)
		}
		if ctx.Err() == nil {
			v.fail(err)
		}
	}()
}

// NextCamera goes on with another camera, if there is one.
func (v *Video) NextCamera() {
	v.mu.Lock()
	on := v.stop != nil && v.count > 1
	if on {
		v.index++
	}
	v.mu.Unlock()
	if on {
		v.Camera(true)
	}
}

// film sends the pictures of the camera chosen until ctx ends.
func (v *Video) film(ctx context.Context) error {
	sources, err := v.cfg.cameras(ctx, v.cfg.FFmpeg)
	if err != nil {
		return err
	}
	if len(sources) == 0 {
		return camera.ErrCamera
	}
	v.mu.Lock()
	v.count = len(sources)
	source := sources[v.index%len(sources)]
	v.mu.Unlock()

	// The encoder takes the newest picture, and those it has no time for are
	// left out.
	latest := make(chan *image.YCbCr, 1)
	encoding := make(chan error, 1)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		defer crash.Recover("encoder of a call", func(p *crash.Panic) { encoding <- p; cancel() })
		err := v.encode(ctx, source.Front, latest)
		encoding <- err
		cancel()
	}()
	err = source.Run(ctx, pictureSize, func(p *image.YCbCr) {
		select {
		case <-latest:
		default:
		}
		latest <- p
	})
	cancel()
	if failed := <-encoding; failed != nil && !errors.Is(failed, context.Canceled) {
		return failed
	}
	return err
}

// encode sends the pictures that come.
func (v *Video) encode(ctx context.Context, front bool, latest <-chan *image.YCbCr) error {
	var enc videoEncoder
	var size image.Point
	defer func() {
		if enc != nil {
			enc.Close(context.Background())
		}
	}()
	payloader := &codecs.VP8Payloader{EnablePictureID: true}
	small, count := false, 0
	for {
		var p *image.YCbCr
		select {
		case <-ctx.Done():
			return ctx.Err()
		case p = <-latest:
		}
		// One clock for all the cameras of a call.
		at := time.Since(v.began)
		v.mu.Lock()
		bits, tuned, key := v.bits, v.tuned, v.key
		v.tuned, v.key = false, false
		v.mu.Unlock()
		// The user sees every other of their own pictures.
		if count++; count%2 == 1 && v.cfg.Own != nil {
			own := image.NewRGBA(image.Rectangle{Max: p.Rect.Size().Div(2)})
			(&resample.VideoScaler{Colors: resample.Colors{Limited: true}, Rough: true}).ResizeInto(own, p, nil)
			v.cfg.Own(turned(own, 0, front))
		}
		if small = bits < smallBelow || small && bits < wholeAbove; small {
			p = halved(p)
		}
		if enc == nil || p.Rect.Size() != size {
			if enc != nil {
				enc.Close(context.Background())
				enc = nil
			}
			var err error
			size = p.Rect.Size()
			if enc, err = openEncoder(ctx, size, bits/1000); err != nil {
				return err
			}
			key = true
		} else if tuned {
			if err := enc.SetBitrate(ctx, bits/1000); err != nil {
				return err
			}
		}
		frames, err := enc.Encode(ctx, p, at, time.Second/camera.Rate, key)
		if err != nil {
			return err
		}
		if len(frames) == 0 && key {
			v.KeyFrame()
		}
		v.mu.Lock()
		header := v.header
		v.mu.Unlock()
		header.Timestamp += uint32(at * 90 / time.Millisecond)
		for _, data := range frames {
			parts := payloader.Payload(mtu, data)
			for i, part := range parts {
				header.Marker = i == len(parts)-1
				_ = v.cfg.Send(&rtp.Packet{Header: header, Payload: part})
				header.SequenceNumber++
			}
		}
		v.mu.Lock()
		v.header.SequenceNumber = header.SequenceNumber
		v.mu.Unlock()
	}
}

// halved is p at half the size, each sample the mean of four.
func halved(p *image.YCbCr) *image.YCbCr {
	size := p.Rect.Size().Div(4).Mul(2)
	out := image.NewYCbCr(image.Rectangle{Max: size}, image.YCbCrSubsampleRatio420)
	half := func(dst []byte, to int, src []byte, from, w, h int) {
		for y := range h {
			a, b := src[2*y*from:], src[(2*y+1)*from:]
			row := dst[y*to:][:w]
			for x := range row {
				row[x] = byte((int(a[2*x]) + int(a[2*x+1]) + int(b[2*x]) + int(b[2*x+1]) + 2) / 4)
			}
		}
	}
	half(out.Y, out.YStride, p.Y, p.YStride, size.X, size.Y)
	half(out.Cb, out.CStride, p.Cb, p.CStride, size.X/2, size.Y/2)
	half(out.Cr, out.CStride, p.Cr, p.CStride, size.X/2, size.Y/2)
	return out
}

// Close ends the pictures both ways and lets go of the camera.
func (v *Video) Close() {
	v.cancel()
	v.mu.Lock()
	if v.stop != nil {
		v.stop()
		v.stop = nil
	}
	v.mu.Unlock()
	v.wg.Wait()
}
