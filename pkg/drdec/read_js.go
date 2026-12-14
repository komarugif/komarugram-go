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
