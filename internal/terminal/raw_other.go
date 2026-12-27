// SPDX-License-Identifier: Unlicense OR MIT

//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package terminal

import "os"

func makeRaw(in, out *os.File) (restore func(), err error) { return nil, ErrUnsupported }

func size(out *os.File) (w, h int, err error) { return 0, 0, ErrUnsupported }

func watchSize(t *Terminal) {}

// RedirectStderr does nothing: there is no screen to keep clean.
func RedirectStderr(file *os.File) (restore func(), err error) { return func() {}, nil }
