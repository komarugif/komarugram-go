// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package ui

type pageWindows struct{}

func (*App) syncPageWindows(bool) {}

// announces tells that announce does something here: elsewhere than in a
// browser nothing has a screen reader say a text.
const announces = false

func announce(string) {}
