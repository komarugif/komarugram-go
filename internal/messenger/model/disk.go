// SPDX-License-Identifier: Unlicense OR MIT

package model

// DiskState is a store whose local cache may find no room on the disk: what
// Telegram sends is shown then, and not kept.
type DiskState interface {
	DiskFull() bool
}
