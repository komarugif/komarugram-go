// SPDX-License-Identifier: Unlicense OR MIT

//go:build openbsd

package diskspace

import "golang.org/x/sys/unix"

func capacity(path string) (int64, int64) {
	var s unix.Statfs_t
	if unix.Statfs(path, &s) != nil {
		return 0, 0
	}
	return int64(s.F_bsize) * int64(s.F_blocks), int64(s.F_bsize) * max(0, int64(s.F_bavail))
}
