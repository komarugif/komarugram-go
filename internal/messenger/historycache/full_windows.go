// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import "golang.org/x/sys/windows"

// What the system answers a write with on a disk without room.
const (
	errNoSpace = windows.ERROR_DISK_FULL
	errQuota   = windows.ERROR_HANDLE_DISK_FULL
)
