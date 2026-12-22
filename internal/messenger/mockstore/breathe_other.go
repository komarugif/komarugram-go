// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package mockstore

// breathe gives the page of a browser its turn; there is none here.
func breathe() {}

// paintAlone lets one picture be painted at a time in a browser; here they
// are painted together.
func paintAlone() func() { return func() {} }
