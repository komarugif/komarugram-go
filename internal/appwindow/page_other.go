// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package appwindow

import "gioui.org/io/event"

// pageView is the window's place in a page; only a browser has one.
type pageView struct{}

func (pageView) take(event.Event) {}
