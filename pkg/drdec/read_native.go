// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package drdec

import (
	"context"
	"errors"
	"io"
	"time"

	"komarugram/pkg/sandbox"
)

func registerReader(ctx context.Context, rt *sandbox.Runtime) error {
	_, err := rt.Wazero().NewHostModuleBuilder("host").NewFunctionBuilder().WithFunc(hostRead).Export("read").Instantiate(ctx)
	return err
}

// hostRead is host.read: n bytes of the calling decoder's file at offset
// into ptr in its memory; the bytes read, or -1.
func hostRead(ctx context.Context, m sandbox.Module, offset int64, ptr, n int32) int32 {
	f, _ := ctx.Value(fileKey{}).(*fileState)
	if f == nil || offset < 0 || n < 0 {
		return -1
	}
	if offset >= f.size || n == 0 {
		return 0
	}
	n = int32(min(int64(n), f.size-offset))
	dst, ok := m.Memory().Read(uint32(ptr), uint32(n))
	if !ok {
		return -1
	}
	started := time.Now()
	k, err := f.r.ReadAt(dst, offset)
	f.spent += time.Since(started)
	if k == 0 && err != nil {
		return -1
	}
	return int32(k)
}

func (d *Decoder) readPCM() ([]byte, error) {
	n, err := d.call("drw_read", d.handle)
	if err != nil {
		return nil, err
	}
	frames := int(int32(n))
	if frames <= 0 {
		return nil, io.EOF
	}
	if frames > chunk {
		return nil, errors.New("drdec: read too much")
	}
	ptr, err := d.call("drw_pcm", d.handle)
	if err != nil {
		return nil, err
	}
	raw, ok := d.module.Memory().Read(uint32(ptr), uint32(2*frames*d.channels))
	if !ok {
		return nil, errors.New("drdec: samples lie outside sandbox memory")
	}
	return raw, nil
}
