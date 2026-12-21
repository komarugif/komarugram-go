// SPDX-License-Identifier: Unlicense OR MIT

//go:build linux || darwin || freebsd || dragonfly

package diskspace

import "golang.org/x/sys/unix"

func capacity(path string) (int64, int64) {
	var s unix.Statfs_t
	if unix.Statfs(path, &s) != nil {
		return 0, 0
	}
	return int64(s.Bsize) * int64(s.Blocks), int64(s.Bsize) * max(0, int64(s.Bavail))
}
