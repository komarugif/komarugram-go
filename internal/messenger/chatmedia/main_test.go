// SPDX-License-Identifier: Unlicense OR MIT

package chatmedia

import (
	"os"
	"testing"

	"komarugram/pkg/hwvideo"
	"komarugram/pkg/sandbox"
)

// TestMain gives the decoders the limit of a machine that draws on the CPU
// (sandbox.FrameSlow): the tests run close together, and often in a virtual
// machine, where at the limit of a real one a sticker's frame failed now and
// then. Run as the helper that decodes on the GPU (hardwareHelperEnv), the
// test binary serves it, as the client's binary does with its flag.
func TestMain(m *testing.M) {
	switch os.Getenv(hardwareHelperEnv) {
	case "":
	case hardwareHelperFails:
		os.Exit(1)
	default:
		_ = hwvideo.Serve(os.Stdin, os.Stdout)
		os.Exit(0)
	}
	sandbox.SetSoftwareRendered(true)
	os.Exit(m.Run())
}
