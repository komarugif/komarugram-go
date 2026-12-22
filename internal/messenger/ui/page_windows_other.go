// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package ui

type pageWindows struct{}

func (*App) syncPageWindows(bool) {}
