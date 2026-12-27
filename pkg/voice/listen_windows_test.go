// SPDX-License-Identifier: Unlicense OR MIT

package voice

import "testing"

// Windows' devices are named; a machine without any has none, and no error.
func TestDevices(t *testing.T) {
	microphones, speakers, err := Devices()
	if err != nil {
		t.Skipf("no sound here: %v", err)
	}
	for _, d := range append(microphones, speakers...) {
		if d.ID == "" || d.Name == "" {
			t.Errorf("%+v", d)
		}
	}
	t.Logf("%d microphones, %d speakers", len(microphones), len(speakers))
}
