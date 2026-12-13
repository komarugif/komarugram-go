// SPDX-License-Identifier: Unlicense OR MIT

//go:build !windows

package miniapp

import "os/exec"

// holdTree holds the process tree of the browser on Windows, where a
// launcher hands the work off; elsewhere the process started is the
// browser, and the bridge owns it as it is.
func holdTree(*exec.Cmd) (func(), error) { return func() {}, nil }
