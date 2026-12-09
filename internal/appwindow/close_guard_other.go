// SPDX-License-Identifier: Unlicense OR MIT

//go:build !windows

package appwindow

// guardViewClose does nothing where the platform has no native windows to
// guard: the close guard keeps a hosted window of another thread from
// handing the keyboard focus back to the window being destroyed.
func (w *Window) guardViewClose() {}
