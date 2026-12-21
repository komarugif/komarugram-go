// SPDX-License-Identifier: Unlicense OR MIT

//go:build netbsd

package diskspace

import "golang.org/x/sys/unix"

func capacity(path string) (int64, int64) {
	var s unix.Statvfs_t
	if unix.Statvfs(path, &s) != nil {
		return 0, 0
	}
	return int64(s.Frsize) * int64(s.Blocks), int64(s.Frsize) * max(0, int64(s.Bavail))
}
