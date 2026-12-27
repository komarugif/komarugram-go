// SPDX-License-Identifier: Unlicense OR MIT

//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package terminal

import "os"

// RedirectStderr has what the process writes to os.Stderr go to file, and
// returns what gives it back.
func RedirectStderr(file *os.File) (restore func(), err error) {
	kept := os.Stderr
	os.Stderr = file
	return func() { os.Stderr = kept }, nil
}
