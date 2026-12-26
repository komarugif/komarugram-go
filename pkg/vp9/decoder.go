// SPDX-License-Identifier: Unlicense OR MIT

// Package vp9 decodes the VP9 video Telegram uses for animated stickers and
// custom emoji, without cgo.
//
// The decoder is libvpx compiled to WebAssembly and executed by pkg/sandbox. Frames
// arrive from strangers, so the decoder runs in a sandbox: it can only read the
// bytes the host writes into its linear memory, and a frame that makes it fail
// takes down nothing but its own instance. Limits caps what a hostile file can
// make an instance take: memory, time, and the size of the frames copied out
// of it. The container is not parsed here at all — see the webm package, which
// does that in Go and hands over only the compressed frames.
package vp9

import (
	"context"
	_ "embed"
	"fmt"
	"image"
	"time"

	"komarugram/pkg/sandbox"
	"komarugram/pkg/webm"
)

//go:embed vpxdec.wasm.zst
var vpxWasm []byte

// Limits bounds what a hostile file can make the decoder take.
type Limits struct {
	sandbox.Limits
	// MaxSide is the largest frame width or height accepted, whether the
	// container or the bitstream states it. Frames are copied out of the
	// sandbox into Go memory, so this bounds what the host allocates.
	MaxSide int
}

// DefaultLimits suit stickers and custom emoji, which Telegram caps at 512
// pixels a side. A 512x512 sticker keeps about 3 MiB in its decoder and takes
// a few milliseconds a frame. An operation is a frame's (sandbox.FrameSlow);
// one over the limit is tried once more (Sticker's seek).
var DefaultLimits = Limits{
	Limits:  sandbox.Limits{Memory: 32 << 20, PerFrame: true},
	MaxSide: 512,
}

// Runtime compiles the decoder once; each stream then gets its own instance.
type Runtime struct {
	sandbox  *sandbox.Runtime
	compiled sandbox.CompiledModule
	maxSide  int
}

// NewRuntime compiles the embedded libvpx build under DefaultLimits.
func NewRuntime(ctx context.Context) (*Runtime, error) {
	return NewRuntimeWithLimits(ctx, DefaultLimits)
}

// NewRuntimeWithLimits compiles the embedded libvpx build under limits.
func NewRuntimeWithLimits(ctx context.Context, limits Limits) (*Runtime, error) {
	if limits.MaxSide <= 0 {
		return nil, fmt.Errorf("vp9: frame side limit %d is out of range", limits.MaxSide)
	}
	rt, err := sandbox.NewRuntime(ctx, limits.Limits)
	if err != nil {
		return nil, err
	}
	// libvpx is a C library, so its libc wants the WASI imports. It gets no
	// preopened directories, no arguments and no environment.
	if err := rt.EnableWASI(ctx); err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("wasi: %w", err)
	}
	compiled, err := rt.CompileZstdModule(ctx, vpxWasm)
	if err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("compile libvpx: %w", err)
	}
	return &Runtime{sandbox: rt, compiled: compiled, maxSide: limits.MaxSide}, nil
}

// Close tears down every decoder created by this runtime.
func (r *Runtime) Close(ctx context.Context) error {
	return r.sandbox.Close(ctx)
}

// Budget returns the memory budget this runtime's decoders draw on.
func (r *Runtime) Budget() *sandbox.Budget { return r.sandbox.Budget() }

// Decoder is one VP9 stream in its own sandbox.
type Decoder struct {
	runtime *Runtime
	module  sandbox.Module
	handle  uint64
	scratch *image.YCbCr
	// frame is the last frame, read in place in sandbox memory.
	frame     image.YCbCr
	functions map[string]sandbox.Function
}

// NewDecoder starts a decoder instance.
func (r *Runtime) NewDecoder(ctx context.Context) (*Decoder, error) {
	module, err := r.sandbox.Open(ctx, r.compiled)
	if err != nil {
		return nil, fmt.Errorf("instantiate libvpx: %w", err)
	}
	started := time.Now()
	decoder := &Decoder{runtime: r, module: module}
	handle, err := decoder.call(ctx, "vpxw_new")
	if err == nil && handle == 0 {
		err = fmt.Errorf("vp9: decoder init failed")
	}
	if err == nil {
		err = r.sandbox.Check(ctx, module, started)
	}
	if err != nil {
		_ = module.Close(ctx)
		return nil, err
	}
	decoder.handle = handle
	return decoder, nil
}

func (d *Decoder) call(ctx context.Context, name string, args ...uint64) (uint64, error) {
	fn := d.functions[name]
	if fn == nil {
		fn = d.module.ExportedFunction(name)
		if fn == nil {
			return 0, fmt.Errorf("vp9: missing export %s", name)
		}
		if d.functions == nil {
			d.functions = make(map[string]sandbox.Function)
		}
		d.functions[name] = fn
	}
	res, err := fn.Call(ctx, args...)
	if err != nil {
		return 0, fmt.Errorf("vp9: %s: %w", name, err)
	}
	if len(res) == 0 {
		return 0, nil
	}
	return res[0], nil
}

// Decode decodes one compressed frame and returns it as planar YCbCr. The
// image lies in the sandbox's memory: it holds until the next call into the
// decoder, or Close. A decode that overruns the time limit closes the
// decoder.
func (d *Decoder) Decode(ctx context.Context, packet []byte) (*image.YCbCr, error) {
	if len(packet) == 0 {
		return nil, fmt.Errorf("vp9: empty packet")
	}
	started := time.Now()
	frame, err := d.decode(ctx, packet)
	if err != nil {
		return nil, err
	}
	if err := d.runtime.sandbox.Check(ctx, d.module, started); err != nil {
		return nil, fmt.Errorf("vp9: %w", err)
	}
	if slowFault != nil && slowFault() {
		// A test's: this decode took longer than the limit.
		_ = d.module.Close(ctx)
		return nil, fmt.Errorf("vp9: %w", sandbox.ErrSlow)
	}
	return frame, nil
}

// slowFault, set by a test, has a decode fail as one that took longer than
// the limit when it reports true.
var slowFault func() bool

// Close releases this decoder's sandbox.
func (d *Decoder) Close(ctx context.Context) {
	if d.module == nil {
		return
	}
	if d.handle != 0 {
		_, _ = d.call(ctx, "vpxw_drop", d.handle)
	}
	_ = d.module.Close(ctx)
	d.module = nil
	// A frame read in place would keep the sandbox's memory alive.
	d.frame, d.scratch = image.YCbCr{}, nil
}

// CodecID is the Matroska codec id this package decodes.
const CodecID = "V_VP9"

// Supported reports whether a demuxed file can be played here.
func Supported(file *webm.File) bool {
	return file != nil && file.CodecID == CodecID
}
