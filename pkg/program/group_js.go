// SPDX-License-Identifier: Unlicense OR MIT

package program

import (
	"context"
	"errors"
	"io/fs"
	"os/exec"
)

// A page in a browser starts no programs: os/exec fails to start any, and
// these only keep the callers' code the same as on the desktop.

func noWindow(cmd *exec.Cmd) {}

// Group does nothing: no process is started to group.
func Group(cmd *exec.Cmd) {}

// KillGroup has nothing to kill.
func KillGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return errors.ErrUnsupported
}

func isExecutable(info fs.FileInfo) bool { return false }

// FileVersion is for Windows programs.
func FileVersion(ctx context.Context, path string) (product, version string, err error) {
	return "", "", errors.ErrUnsupported
}
