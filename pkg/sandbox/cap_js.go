// SPDX-License-Identifier: Unlicense OR MIT

package sandbox

// CapMemory is module with the memory it may grow to capped at limit bytes,
// for a module that runs in a worker of its own rather than in those of the
// decoders, as the wallet's engine does. The rest of it is as it was.
func CapMemory(module []byte, limit uint64) ([]byte, error) {
	capped, _, err := capMemory(module, limit/pageSize)
	return capped, err
}
