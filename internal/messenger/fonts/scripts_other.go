// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package fonts

// newScripts returns nothing: the shaper finds the fonts of the system.
func newScripts() scriptLoader { return nil }

func languages() []string { return nil }
