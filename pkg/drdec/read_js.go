// SPDX-License-Identifier: Unlicense OR MIT

package drdec

import (
	"context"
	"io"
	"time"

	"komarugram/pkg/sandbox"
)

func registerReader(ctx context.Context, rt *sandbox.Runtime) error {
	rt.SetReader(func(ctx context.Context) (io.ReaderAt, int64) {
		f := ctx.Value(fileKey{}).(*fileState)
		return f, f.size
	})
	return ctx.Err()
}
func (f *fileState) ReadAt(p []byte, off int64) (int, error) {
	started := time.Now()
	n, err := f.r.ReadAt(p, off)
	f.spent += time.Since(started)
	return n, err
}

func (d *Decoder) readPCM() ([]byte, error) {
	started, spent := time.Now(), d.file.spent
	raw, err := d.module.PCM(d.ctx, "dr", d.handle, nil, 0, 0, chunk, d.channels)
	if err != nil {
		return nil, err
	}
	if err := d.runtime.sandbox.Check(d.ctx, d.module, started.Add(d.file.spent-spent)); err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, io.EOF
	}
	return raw, nil
}
