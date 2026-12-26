// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
)

// phoneRender is the least window of a phone held upright the renders draw, in
// dp: 360 is what most narrow ones are.
var phoneRender = image.Pt(360, 780)

// renderSize is the window a render draws what it draws in size: size itself,
// or, with RENDER_PHONE set, one as wide as a phone's, tall enough for what
// wraps in it. scale is the pixels of a dp. cmd/render-all draws the screens a
// phone shows both ways, the phone's into the directory phone.
func renderSize(size image.Point, scale float32) image.Point {
	if os.Getenv("RENDER_PHONE") == "" {
		return size
	}
	px := func(dp int) int { return int(float32(dp) * scale) }
	return image.Pt(px(phoneRender.X), max(px(phoneRender.Y), size.Y))
}
