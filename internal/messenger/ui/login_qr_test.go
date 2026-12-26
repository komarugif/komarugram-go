// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"strings"
	"testing"

	"rsc.io/qr"

	"gioui.org/layout"
	"gioui.org/unit"
)

// TestQRHoleLeavesTheCodeReadable checks that the logo takes out of the
// code few enough modules for its correction, Quartile, which restores a
// quarter of the codewords, at the densities of screens, and none of a
// finder pattern.
func TestQRHoleLeavesTheCodeReadable(t *testing.T) {
	for _, token := range []int{24, 44} {
		code, err := qr.Encode("tg://login?token="+strings.Repeat("A", token), qr.Q)
		if err != nil {
			t.Fatal(err)
		}
		for _, density := range []float32{1, 1.25, 1.5, 2, 3} {
			dp := func(v unit.Dp) int { return int(float32(v)*density + 0.5) }
			modulePx := max(dp(qrMaxSize)/code.Size, 1)
			hole := qrHole(code.Size, modulePx, dp(qrLogoSize)+2*dp(qrLogoGap))
			// The codewords lie in blocks of 2×4 modules: a token of
			// Telegram's, 44 characters, makes a code of 41 modules with 48
			// codewords to restore, and the 13×13 modules of the hole touch
			// about 35 of them. This keeps that margin.
			if share := float64(hole.Dx()*hole.Dy()) / float64(code.Size*code.Size); share > 0.13 {
				t.Errorf("%d modules, density %v: the logo covers %.1f%% of the modules", code.Size, density, 100*share)
			}
			finders := []image.Rectangle{
				image.Rect(0, 0, 8, 8),
				image.Rect(code.Size-8, 0, code.Size, 8),
				image.Rect(0, code.Size-8, 8, code.Size),
			}
			for _, f := range finders {
				if hole.Overlaps(f) {
					t.Errorf("%d modules, density %v: the logo %v covers the finder %v", code.Size, density, hole, f)
				}
			}
			if hole.Min.X+hole.Max.X != code.Size || hole.Min.Y != hole.Min.X || hole.Dx() != hole.Dy() {
				t.Errorf("%d modules, density %v: hole %v is not a square in the middle", code.Size, density, hole)
			}
		}
	}
}

// TestQRLogoShrinksWithTheCode checks the logo keeps its share of a code
// that a low window shrinks.
func TestQRLogoShrinksWithTheCode(t *testing.T) {
	gtx := layout.Context{Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	full, _ := qrLogoPx(gtx, gtx.Dp(qrMaxSize))
	small, gap := qrLogoPx(gtx, gtx.Dp(qrMinSize))
	if full != gtx.Dp(qrLogoSize) {
		t.Errorf("logo of a full code is %d px, want %d", full, gtx.Dp(qrLogoSize))
	}
	if want := full * gtx.Dp(qrMinSize) / gtx.Dp(qrMaxSize); small != want || gap < 1 {
		t.Errorf("logo of a small code is %d px with gap %d, want %d", small, gap, want)
	}
}
