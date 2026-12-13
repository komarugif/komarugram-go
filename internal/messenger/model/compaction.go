// SPDX-License-Identifier: Unlicense OR MIT

package model

// Compaction is where the compaction of an account's local cache stands:
// the cache gives back to the disk the space of what it no longer keeps,
// and is held for all that time, seconds for a large one.
type Compaction struct {
	// Running is set while the cache is compacted.
	Running bool
	// Done counts the compactions finished since the cache was opened, and
	// Freed is what the last of them gave back to the disk, in bytes.
	Done  int
	Freed int64
}

// CacheCompaction is a store whose local cache compacts itself. A window
// shows nothing that reads the cache while it runs: what reads it would
// wait for it, and the window would hang.
type CacheCompaction interface {
	// Compaction tells where the compaction stands, without waiting for
	// the cache.
	Compaction() Compaction
}
