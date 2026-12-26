// SPDX-License-Identifier: Unlicense OR MIT

//go:build !windows

package appwindow

type nativeWindowIcon struct{}

func (*Window) setNativeIconView(uintptr) {}

func (w *Window) applyIcon() {
	w.Window.Option(w.host.windowIcon())
}
