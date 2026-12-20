// SPDX-License-Identifier: Unlicense OR MIT

//go:build !windows && !linux && !darwin && !freebsd && !dragonfly && !openbsd && !netbsd

package storage

import "os"

func volume(string) (string, int64, int64)               { return "", 0, 0 }
func allocated(_ string, info os.FileInfo) (int64, bool) { return info.Size(), true }
