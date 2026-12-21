// SPDX-License-Identifier: Unlicense OR MIT

//go:build !windows

package historycache

import "syscall"

// What the system answers a write with on a disk without room, and past the
// user's quota of it.
const (
	errNoSpace = syscall.ENOSPC
	errQuota   = syscall.EDQUOT
)
