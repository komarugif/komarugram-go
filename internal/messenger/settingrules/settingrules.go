// SPDX-License-Identifier: Unlicense OR MIT

// Package settingrules is what the settings of the clients share, with windows
// (package ui) and in a terminal (package cli), but for how they are drawn:
// what there is to choose from, what goes with what, and how it is worded. A
// setting offered by both is described here, so that both offer the same.
package settingrules

import (
	"strings"
)

import ()

// ErrorText is err on one line, cut to what a notice has room for.
func ErrorText(err error) string {
	if err == nil {
		return ""
	}
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len([]rune(s)) > 220 {
		s = string([]rune(s)[:220]) + "…"
	}
	return s
}
