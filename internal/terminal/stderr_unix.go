// SPDX-License-Identifier: Unlicense OR MIT

//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package terminal

import (
	"os"

	"golang.org/x/sys/unix"
)

// RedirectStderr has what the process writes to the standard error, C
// libraries too, go to file, and returns what gives it back: written to the
// terminal, it would come over the screen.
func RedirectStderr(file *os.File) (restore func(), err error) {
	kept, err := unix.Dup(unix.Stderr)
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(kept)
	if err := unix.Dup2(int(file.Fd()), unix.Stderr); err != nil {
		unix.Close(kept)
		return nil, err
	}
	return func() {
		unix.Dup2(kept, unix.Stderr)
		unix.Close(kept)
	}, nil
}
