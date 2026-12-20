// SPDX-License-Identifier: Unlicense OR MIT

package lottie_test

import (
	"os"
	"testing"

	"komarugram/pkg/sandbox"
)

// TestMain gives the decoders the limit of a machine that draws on the CPU
// (sandbox.FrameSlow), as the tests of the UI and of the media have: the
// tests run close together, and often in a virtual machine, where at the
// limit of a real one a frame failed now and then.
func TestMain(m *testing.M) {
	sandbox.SetSoftwareRendered(true)
	os.Exit(m.Run())
}
