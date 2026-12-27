// SPDX-License-Identifier: Unlicense OR MIT

// Package vp8 encodes and decodes the pictures of a call. It is libvpx's VP8
// compiled to WebAssembly (build/vp8shim.c) and run in a sandbox, as pkg/vp9
// does with stickers: the other side of a call is a stranger, and pictures
// that make the decoder fail take down nothing but it.
package vp8

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"image"
	"time"

	"komarugram/pkg/sandbox"
)

//go:embed vp8.wasm.zst
var module []byte

const (
	// maxSide and maxPixels bound what the other side may send: more than
	// any client of Telegram does, and little enough for the module's arena.
	maxSide   = 1920
	maxPixels = 1280 * 1280
	maxFrame  = 1 << 20
	// speed is the encoder's, of 1 to 16: what WebRTC takes for a fast
	// machine, as WebAssembly is no faster than half of one.
	speed = 10
)

var limits = sandbox.Limits{Memory: 48 << 20, Slow: 2 * time.Second}

// ErrBroken is a frame that is no VP8, or one of a size not taken.
var ErrBroken = errors.New("vp8: a broken frame")

// instance is the module running, with what both ways need of it.
type instance struct {
	sandbox   *sandbox.Runtime
	compiled  sandbox.CompiledModule
	module    sandbox.Module
	functions map[string]sandbox.Function
}

func open(ctx context.Context) (*instance, error) {
	rt, err := sandbox.NewRuntime(ctx, limits)
	if err != nil {
		return nil, err
	}
	i := &instance{sandbox: rt, functions: map[string]sandbox.Function{}}
	err = rt.EnableWASI(ctx)
	if err == nil {
		if i.compiled, err = rt.CompileZstdModule(ctx, module); err == nil {
			i.module, err = rt.Open(ctx, i.compiled)
		}
	}
	if err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("vp8: %w", err)
	}
	return i, nil
}

func (i *instance) call(ctx context.Context, name string, args ...uint64) (uint64, error) {
	fn := i.functions[name]
	if fn == nil {
		if fn = i.module.ExportedFunction(name); fn == nil {
			return 0, fmt.Errorf("vp8: missing export %s", name)
		}
		i.functions[name] = fn
	}
	started := time.Now()
	res, err := fn.Call(ctx, args...)
	if err == nil {
		err = i.sandbox.Check(ctx, i.module, started)
	}
	if err != nil {
		return 0, fmt.Errorf("vp8: %s: %w", name, err)
	}
	if len(res) == 0 {
		return 0, nil
	}
	return res[0], nil
}

// Encoder encodes pictures of one size as they are taken.
type Encoder struct {
	*instance
	size   image.Point
	handle uint64
	planes [3]struct{ at, stride uint32 }
}

// NewEncoder starts an encoder of pictures of size, both sides even, that
// makes kbps thousand bits a second.
func NewEncoder(ctx context.Context, size image.Point, kbps int) (*Encoder, error) {
	if size.X <= 0 || size.Y <= 0 || size.X%2 != 0 || size.Y%2 != 0 || size.X > maxSide || size.Y > maxSide || size.X*size.Y > maxPixels {
		return nil, fmt.Errorf("vp8: pictures of %v", size)
	}
	i, err := open(ctx)
	if err != nil {
		return nil, err
	}
	e := &Encoder{instance: i, size: size}
	e.handle, err = e.call(ctx, "vp8c_encoder", uint64(size.X), uint64(size.Y), uint64(kbps), speed)
	if err == nil && e.handle == 0 {
		err = errors.New("vp8: the encoder did not start")
	}
	for p := range e.planes {
		if err != nil {
			break
		}
		var at, stride uint64
		if at, err = e.call(ctx, "vp8c_in_plane", e.handle, uint64(p)); err == nil {
			stride, err = e.call(ctx, "vp8c_in_stride", e.handle, uint64(p))
		}
		e.planes[p].at, e.planes[p].stride = uint32(at), uint32(stride)
	}
	if err != nil {
		e.Close(ctx)
		return nil, err
	}
	return e, nil
}

// Size is that of the pictures.
func (e *Encoder) Size() image.Point { return e.size }

// SetBitrate changes how many thousand bits a second it makes.
func (e *Encoder) SetBitrate(ctx context.Context, kbps int) error {
	status, err := e.call(ctx, "vp8c_bitrate", e.handle, uint64(max(kbps, 1)))
	if err == nil && int32(status) != 0 {
		err = fmt.Errorf("vp8: %d kbit/s: status %d", kbps, int32(status))
	}
	return err
}

// Encode encodes a picture of 4:2:0 taken at at, as one that needs none before
// it if key is set. The frame is nil where it is left out, to keep to the
// bits.
func (e *Encoder) Encode(ctx context.Context, p *image.YCbCr, at, lasts time.Duration, key bool) (frame []byte, isKey bool, err error) {
	if p.Rect.Size() != e.size || p.SubsampleRatio != image.YCbCrSubsampleRatio420 {
		return nil, false, fmt.Errorf("vp8: a picture of %v for an encoder of %v", p.Rect.Size(), e.size)
	}
	memory := e.module.Memory()
	for n, src := range [][]byte{p.Y, p.Cb, p.Cr} {
		w, h, stride := e.size.X, e.size.Y, p.YStride
		if n > 0 {
			w, h, stride = w/2, h/2, p.CStride
		}
		to := e.planes[n]
		for y := range h {
			if !memory.Write(to.at+uint32(y)*to.stride, src[y*stride:][:w]) {
				return nil, false, errors.New("vp8: a plane outside the sandbox")
			}
		}
	}
	asked := uint64(0)
	if key {
		asked = 1
	}
	n, err := e.call(ctx, "vp8c_encode", e.handle, uint64(at.Milliseconds()), uint64(max(lasts.Milliseconds(), 1)), asked)
	if err != nil {
		return nil, false, err
	}
	switch size := int32(n); {
	case size < 0:
		return nil, false, fmt.Errorf("vp8: encode failed with status %d", -size)
	case size == 0:
		return nil, false, nil
	}
	data, err := e.call(ctx, "vp8c_data", e.handle)
	if err != nil {
		return nil, false, err
	}
	was, err := e.call(ctx, "vp8c_key", e.handle)
	if err != nil {
		return nil, false, err
	}
	raw, ok := memory.Read(uint32(data), uint32(n))
	if !ok {
		return nil, false, errors.New("vp8: a frame outside the sandbox")
	}
	return append([]byte(nil), raw...), was == 1, nil
}

// Close ends the encoder.
func (i *instance) Close(ctx context.Context) { _ = i.sandbox.Close(ctx) }

// Decoder decodes the frames of one stream, whose size may change.
type Decoder struct {
	*instance
	handle, in uint64
	waiting    bool // for a key frame
	// dead is set once a frame ended the module: libvpx leaves a broken one
	// by a jump that WebAssembly has not. The next key frame gets a new one.
	dead bool
}

// NewDecoder starts a decoder.
func NewDecoder(ctx context.Context) (*Decoder, error) {
	i, err := open(ctx)
	if err != nil {
		return nil, err
	}
	d := &Decoder{instance: i, waiting: true}
	if err := d.start(ctx); err != nil {
		d.Close(ctx)
		return nil, err
	}
	return d, nil
}

func (d *Decoder) start(ctx context.Context) (err error) {
	if d.handle, err = d.call(ctx, "vp8c_decoder"); err == nil {
		d.in, err = d.call(ctx, "vp8c_alloc", maxFrame)
	}
	if err == nil && (d.handle == 0 || d.in == 0) {
		err = errors.New("vp8: the decoder did not start")
	}
	return err
}

func (d *Decoder) restart(ctx context.Context) (err error) {
	_ = d.module.Close(ctx)
	clear(d.functions)
	fresh, err := d.sandbox.Open(ctx, d.compiled)
	if err != nil {
		return fmt.Errorf("vp8: %w", err)
	}
	d.module = fresh
	return d.start(ctx)
}

// Waiting reports whether the next frame has to be a key frame: at first, and
// after one that was broken or never came (Lose).
func (d *Decoder) Waiting() bool { return d.waiting }

// Lose tells that a frame never came: those after it are of no use until a
// key frame.
func (d *Decoder) Lose() { d.waiting = true }

// Decode decodes a frame into a picture of its own, nil for a frame that shows
// none, or one that comes while a key frame is waited for.
func (d *Decoder) Decode(ctx context.Context, frame []byte) (*image.YCbCr, error) {
	if len(frame) == 0 || len(frame) > maxFrame {
		d.waiting = true
		return nil, fmt.Errorf("%w: of %d bytes", ErrBroken, len(frame))
	}
	key := frame[0]&1 == 0
	if d.waiting && !key {
		return nil, nil
	}
	if d.dead {
		if err := d.restart(ctx); err != nil {
			return nil, err
		}
	}
	// It is dead unless the end is reached.
	d.dead = true
	p, err := d.decode(ctx, frame, key)
	d.dead = err != nil && !errors.Is(err, ErrBroken)
	return p, err
}

func (d *Decoder) decode(ctx context.Context, frame []byte, key bool) (*image.YCbCr, error) {
	memory := d.module.Memory()
	if !memory.Write(uint32(d.in), frame) {
		return nil, errors.New("vp8: a frame outside the sandbox")
	}
	d.waiting = true
	if key {
		size, err := d.call(ctx, "vp8c_size", d.in, uint64(len(frame)))
		if err != nil {
			return nil, err
		}
		w, h := int(uint32(size)>>16), int(size&0xffff)
		if w == 0 || h == 0 || w > maxSide || h > maxSide || w*h > maxPixels {
			return nil, fmt.Errorf("%w: a picture of %dx%d", ErrBroken, w, h)
		}
	}
	status, err := d.call(ctx, "vp8c_decode", d.handle, d.in, uint64(len(frame)))
	if err != nil {
		return nil, err
	}
	if int32(status) < 0 {
		return nil, fmt.Errorf("%w: status %d", ErrBroken, -int32(status))
	}
	d.waiting = false
	if status == 1 {
		return nil, nil
	}
	w, err := d.call(ctx, "vp8c_width", d.handle)
	if err != nil {
		return nil, err
	}
	h, err := d.call(ctx, "vp8c_height", d.handle)
	if err != nil {
		return nil, err
	}
	if w == 0 || h == 0 || w > maxSide || h > maxSide {
		return nil, ErrBroken
	}
	p := image.NewYCbCr(image.Rect(0, 0, int(w), int(h)), image.YCbCrSubsampleRatio420)
	for n, dst := range [][]byte{p.Y, p.Cb, p.Cr} {
		wide, high, to := int(w), int(h), p.YStride
		if n > 0 {
			wide, high, to = (wide+1)/2, (high+1)/2, p.CStride
		}
		at, err := d.call(ctx, "vp8c_out_plane", d.handle, uint64(n))
		if err != nil {
			return nil, err
		}
		stride, err := d.call(ctx, "vp8c_out_stride", d.handle, uint64(n))
		if err != nil {
			return nil, err
		}
		for y := range high {
			row, ok := memory.Read(uint32(at)+uint32(y)*uint32(stride), uint32(wide))
			if !ok {
				return nil, errors.New("vp8: a plane outside the sandbox")
			}
			copy(dst[y*to:], row)
		}
	}
	return p, nil
}

// KeySize is the size of the pictures from a key frame on, and whether frame is
// one, of a size that is taken.
func KeySize(frame []byte) (size image.Point, key bool) {
	// RFC 6386, 9.1: three bytes, a start code, and two of 14 bits.
	if len(frame) < 10 || frame[0]&1 != 0 || frame[3] != 0x9d || frame[4] != 0x01 || frame[5] != 0x2a {
		return image.Point{}, false
	}
	size = image.Pt(int(frame[6])|int(frame[7]&0x3f)<<8, int(frame[8])|int(frame[9]&0x3f)<<8)
	return size, size.X > 0 && size.Y > 0 && size.X <= maxSide && size.Y <= maxSide && size.X*size.Y <= maxPixels
}
