// SPDX-License-Identifier: Unlicense OR MIT

//go:build !windows && !android

package player

// unsupported reports whether k does not run here: every program does.
func unsupported(k Kind) bool { return k == System }
