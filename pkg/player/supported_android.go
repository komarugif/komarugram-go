// SPDX-License-Identifier: Unlicense OR MIT

package player

// unsupported reports whether k does not run here: any app may play in place
// of the browser's window, which there is none of.
func unsupported(k Kind) bool { return k == Chromium }
