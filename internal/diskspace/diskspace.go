// SPDX-License-Identifier: Unlicense OR MIT

// Package diskspace tells how much room the volumes of the system have and
// how much of it files take.
//
// Volume names the volume path is on, and its capacity and free space,
// which the user may use; "" and 0 where the system does not tell. Allocated
// is what the file at path takes on the disk, and whether that is only a
// guess by its length. In a browser the volume is the site's own storage, and
// its capacity the quota the browser gives it.
package diskspace

// Free is the room left on the volume of path, and its capacity; ok is false
// where it is not known.
func Free(path string) (free, total int64, ok bool) {
	_, total, free = Volume(path)
	return free, total, total > 0
}
