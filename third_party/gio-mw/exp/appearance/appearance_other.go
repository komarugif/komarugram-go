// SPDX-License-Identifier: Unlicense OR MIT

//go:build !linux && !windows && !darwin && !js

package appearance

func startPlatform(m *Monitor) func() {
	return nil
}
