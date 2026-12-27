// SPDX-License-Identifier: Unlicense OR MIT

package opus

import (
	"context"
	_ "embed"
	"encoding/binary"
	"fmt"
	"time"

	"komarugram/pkg/sandbox"
)

// The codec of calls is libopus's encoder and decoder (build/opuscallshim.c),
// in a module of their own beside the decoder of voice messages. What the
// other side of a call sends is as little to be trusted as a voice message.

//go:embed opuscall.wasm.zst
var callWasm []byte

// CallFrame is how many samples a packet of a call has: 20 ms.
const CallFrame = Rate / 50

const (
	// maxCallPacket is the largest a packet of a call is made.
	maxCallPacket = 1275
	// callLoss is how many packets lost a call is ready for, in percent:
	// enough for the encoder to send its coarse copies.
	callLoss = 10
)

// callLimits suit one call: both ways take well under a millisecond a frame.
var callLimits = sandbox.Limits{Memory: 4 << 20, Slow: time.Second}

// Call is the codec of one call, both ways. Encode and Decode are not to be
// called at the same time.
type Call struct {
	sandbox   *sandbox.Runtime
	module    sandbox.Module
	functions map[string]sandbox.Function
	encoder   uint64
	decoder   uint64
	// packet and sound are buffers in sandbox memory.
	packet, sound uint64
	buf           []byte
	pcm           []int16
}

// NewCall starts a codec that sends bitrate bits a second.
func NewCall(ctx context.Context, bitrate int) (*Call, error) {
	rt, err := sandbox.NewRuntime(ctx, callLimits)
	if err != nil {
		return nil, err
	}
	c := &Call{sandbox: rt, functions: map[string]sandbox.Function{}, buf: make([]byte, 2*maxSamples), pcm: make([]int16, maxSamples)}
	if err := c.open(ctx, bitrate); err != nil {
		_ = rt.Close(ctx)
		return nil, err
	}
	return c, nil
}

func (c *Call) open(ctx context.Context, bitrate int) error {
	if err := c.sandbox.EnableWASI(ctx); err != nil {
		return fmt.Errorf("wasi: %w", err)
	}
	compiled, err := c.sandbox.CompileZstdModule(ctx, callWasm)
	if err != nil {
		return fmt.Errorf("compile libopus: %w", err)
	}
	if c.module, err = c.sandbox.Open(ctx, compiled); err != nil {
		return fmt.Errorf("instantiate libopus: %w", err)
	}
	for _, f := range []struct {
		to   *uint64
		name string
		args []uint64
	}{
		{&c.encoder, "opusc_encoder", nil}, {&c.decoder, "opusc_decoder", nil},
		{&c.packet, "opusc_alloc", []uint64{maxPacket}}, {&c.sound, "opusc_alloc", []uint64{2 * maxSamples}},
	} {
		if *f.to, err = c.call(ctx, f.name, f.args...); err != nil {
			return err
		}
		if *f.to == 0 {
			return fmt.Errorf("opus: %s failed", f.name)
		}
	}
	return c.Tune(ctx, bitrate, callLoss)
}

// Tune sets the bits a second to send, and the percent of packets lost to be
// ready for.
func (c *Call) Tune(ctx context.Context, bitrate, loss int) error {
	status, err := c.call(ctx, "opusc_tune", c.encoder, uint64(bitrate), uint64(loss))
	if err == nil && int32(status) != 0 {
		err = fmt.Errorf("opus: %d bits a second: status %d", bitrate, int32(status))
	}
	return err
}

// Close ends the codec and its sandbox.
func (c *Call) Close(ctx context.Context) error { return c.sandbox.Close(ctx) }

// Encode encodes CallFrame samples, 48 kHz mono, into a packet of its own.
func (c *Call) Encode(ctx context.Context, pcm []int16) ([]byte, error) {
	if len(pcm) != CallFrame {
		return nil, fmt.Errorf("opus: a frame of %d samples", len(pcm))
	}
	raw := c.buf[:2*len(pcm)]
	for i, s := range pcm {
		binary.LittleEndian.PutUint16(raw[2*i:], uint16(s))
	}
	if !c.module.Memory().Write(uint32(c.sound), raw) {
		return nil, fmt.Errorf("opus: sound does not fit in sandbox memory")
	}
	n, err := c.call(ctx, "opusc_encode", c.encoder, c.sound, CallFrame, c.packet, maxCallPacket)
	if err != nil {
		return nil, err
	}
	if size := int32(n); size <= 0 || size > maxCallPacket {
		return nil, fmt.Errorf("opus: encode failed with status %d", size)
	}
	packet, ok := c.module.Memory().Read(uint32(c.packet), uint32(n))
	if !ok {
		return nil, fmt.Errorf("opus: the packet lies outside sandbox memory")
	}
	return append([]byte(nil), packet...), nil
}

// Decode decodes a packet, 48 kHz mono. The samples are valid until the next
// call.
func (c *Call) Decode(ctx context.Context, packet []byte) ([]int16, error) {
	if len(packet) == 0 || len(packet) > maxPacket {
		return nil, fmt.Errorf("opus: packet of %d bytes", len(packet))
	}
	return c.decode(ctx, packet, maxSamples, 0)
}

// Lost makes up samples for a packet that did not come: from next, the one
// after it, where that has come, or from the sound before.
func (c *Call) Lost(ctx context.Context, next []byte, samples int) ([]int16, error) {
	if samples <= 0 || samples > maxSamples || samples%(Rate/400) != 0 || len(next) > maxPacket {
		return nil, fmt.Errorf("opus: %d samples to make up", samples)
	}
	fec := uint64(0)
	if len(next) > 0 {
		fec = 1
	}
	return c.decode(ctx, next, samples, fec)
}

func (c *Call) decode(ctx context.Context, packet []byte, samples int, fec uint64) ([]int16, error) {
	if !c.module.Memory().Write(uint32(c.packet), packet) {
		return nil, fmt.Errorf("opus: packet does not fit in sandbox memory")
	}
	n, err := c.call(ctx, "opusc_decode", c.decoder, c.packet, uint64(len(packet)), c.sound, uint64(samples), fec)
	if err != nil {
		return nil, err
	}
	count := int32(n)
	if count < 0 || int(count) > samples {
		return nil, fmt.Errorf("opus: decode failed with status %d", count)
	}
	raw, ok := c.module.Memory().Read(uint32(c.sound), uint32(2*count))
	if !ok {
		return nil, fmt.Errorf("opus: samples lie outside sandbox memory")
	}
	for i := range int(count) {
		c.pcm[i] = int16(binary.LittleEndian.Uint16(raw[2*i:]))
	}
	return c.pcm[:count], nil
}

func (c *Call) call(ctx context.Context, name string, args ...uint64) (uint64, error) {
	fn := c.functions[name]
	if fn == nil {
		if fn = c.module.ExportedFunction(name); fn == nil {
			return 0, fmt.Errorf("opus: missing export %s", name)
		}
		c.functions[name] = fn
	}
	started := time.Now()
	res, err := fn.Call(ctx, args...)
	if err != nil {
		return 0, fmt.Errorf("opus: %s: %w", name, err)
	}
	if err := c.sandbox.Check(ctx, c.module, started); err != nil {
		return 0, fmt.Errorf("opus: %w", err)
	}
	if len(res) == 0 {
		return 0, nil
	}
	return res[0], nil
}
