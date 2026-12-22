// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js && !windows && !linux && !darwin && !freebsd && !dragonfly && !openbsd && !netbsd

package diskspace

import "os"

func Volume(string) (string, int64, int64)               { return "", 0, 0 }
func Allocated(_ string, info os.FileInfo) (int64, bool) { return info.Size(), true }
