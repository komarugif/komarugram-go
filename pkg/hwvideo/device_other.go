// SPDX-License-Identifier: Unlicense OR MIT

//go:build !windows && !(darwin && !ios && cgo && !nometal) && !(linux && !android && cgo && !novulkan)

package hwvideo

// newDevice makes the video decoder of the GPU: Direct3D 11 on Windows,
// Vulkan Video on Linux, VideoToolbox on macOS, none elsewhere. None on
// Android either: the decoder is this program started again (selfCommand),
// and there the process runs the system's program, not the client's.
func newDevice() (device, error) {
	return nil, unsupported("no hardware decoder on this system")
}

// Available reports whether this system has a hardware decoder to try.
func Available() bool { return false }
