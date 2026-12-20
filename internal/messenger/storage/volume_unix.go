// SPDX-License-Identifier: Unlicense OR MIT

//go:build linux || darwin || freebsd || dragonfly || openbsd || netbsd

package storage

import (
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"syscall"
)

func volume(path string) (string, int64, int64) {
	var st unix.Stat_t
	if unix.Stat(path, &st) != nil {
		return "", 0, 0
	}
	total, free := capacity(path)
	return fmt.Sprint(st.Dev), total, free
}
func allocated(_ string, info os.FileInfo) (int64, bool) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return int64(st.Blocks) * 512, false
	}
	return info.Size(), true
}
