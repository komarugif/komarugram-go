// SPDX-License-Identifier: Unlicense OR MIT

package video

import "sync/atomic"

var hardwareDecode atomic.Bool

// SetHardware enables or disables FFmpeg hardware-accelerated decoding
// (-hwaccel auto: D3D11VA on Windows, VAAPI/VDPAU/Vulkan on Linux,
// VideoToolbox on macOS) for opaque video and GIF streams.
func SetHardware(on bool) {
	hardwareDecode.Store(on)
}

// Hardware reports whether FFmpeg hardware decoding is enabled.
func Hardware() bool {
	return hardwareDecode.Load()
}

func hwaccelArgs() []string {
	if !hardwareDecode.Load() {
		return nil
	}
	return []string{"-hwaccel", "auto"}
}
