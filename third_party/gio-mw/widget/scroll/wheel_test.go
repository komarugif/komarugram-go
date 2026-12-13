// SPDX-License-Identifier: Unlicense OR MIT

package scroll

import (
	"math"
	"testing"
	"time"
)

// chromeScroll is how far Chrome scrolled a page by the wheel, measured
// live: the wheel's events and the page's scrollTop at each frame, in
// milliseconds after the first event (docs/SCROLLING.md).
type chromeScroll struct {
	notches []float64 // the time of each notch of 120 pixels
	frames  [][2]float64
}

// Chrome 159 on KDE Plasma 6 under Wayland, at a scale of 1, a notch of a
// mouse through uinput; the same under XWayland.
var (
	chromeNotch = chromeScroll{
		notches: []float64{0},
		frames:  [][2]float64{{0.3, 0}, {17.0, 2}, {33.7, 7}, {49.1, 15}, {65.7, 27}, {82.4, 42}, {92.1, 52}, {108.7, 69}, {121.6, 82}, {138.3, 96}, {151.7, 106}, {168.4, 114}, {183.7, 119}, {214.1, 120}, {227.8, 120}, {261.2, 120}},
	}
	chromeSeries = chromeScroll{
		notches: []float64{0, 30.7, 67.5, 97.0, 131.8},
		frames:  [][2]float64{{14.4, 0}, {31.1, 5}, {56.0, 24}, {72.7, 47}, {89.3, 80}, {101.1, 110}, {117.8, 162}, {131.4, 214}, {144.5, 270}, {158.2, 331}, {172.0, 394}, {185.1, 451}, {198.5, 503}, {212.1, 545}, {225.9, 574}, {240.1, 591}, {254.3, 598}, {269.2, 598}, {283.1, 598}},
	}
)

// TestWheelLikeChrome replays Chrome's wheel through the wheel's animation:
// it starts at the first frame after the first notch, as Chrome's does, and
// the notches after it move the target on when they come.
func TestWheelLikeChrome(t *testing.T) {
	for _, c := range []struct {
		name      string
		scroll    chromeScroll
		tolerance float64
	}{
		// Chrome rounds its scrollTop to whole pixels, and a series's
		// events reach its compositor a little after their time stamps.
		{"notch", chromeNotch, 2},
		{"series", chromeSeries, 18},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := time.Unix(1000, 0)
			at := func(ms float64) time.Time { return base.Add(time.Duration(ms * float64(time.Millisecond))) }
			var w wheelCurve
			notches := c.scroll.notches
			worst := 0.0
			for _, f := range c.scroll.frames {
				for len(notches) > 0 && notches[0] <= f[0] {
					when := at(notches[0])
					if !w.active {
						when = at(f[0])
					}
					w.add(when, NotchPixels, 1)
					notches = notches[1:]
				}
				got := 0.0
				if w.active {
					got = float64(w.value(at(f[0])))
				}
				worst = max(worst, math.Abs(got-f[1]))
			}
			if worst > c.tolerance {
				t.Errorf("the wheel's animation is %.1f pixels from Chrome's, more than %g", worst, c.tolerance)
			}
		})
	}
}

// TestWheelDuration checks the durations of Chromium's inverse-delta
// curve: the further, the shorter, in Dp.
func TestWheelDuration(t *testing.T) {
	for _, c := range []struct {
		distance, pxPerDp float32
		want              time.Duration
	}{
		{120, 1, 200 * time.Millisecond},
		{-40, 1, 200 * time.Millisecond},
		{300, 1, 150 * time.Millisecond},
		{480, 1, 100 * time.Millisecond},
		{2000, 1, 100 * time.Millisecond},
		// A notch at a scale of 2 is 240 pixels, and 120 Dp.
		{240, 2, 200 * time.Millisecond},
	} {
		if got := wheelDuration(c.distance, c.pxPerDp); got != c.want {
			t.Errorf("wheelDuration(%g, %g) = %v, want %v", c.distance, c.pxPerDp, got, c.want)
		}
	}
}

// TestWheelReverses checks that a notch the other way while the list
// scrolls turns it back, to where the notches add up to.
func TestWheelReverses(t *testing.T) {
	base := time.Unix(1000, 0)
	var w wheelCurve
	w.add(base, 120, 1)
	w.add(base.Add(50*time.Millisecond), -120, 1)
	end := base.Add(time.Second)
	if !w.finished(end) || w.value(end) != 0 {
		t.Errorf("after a notch down and one up the list is at %g, finished %v; want 0", w.value(end), w.finished(end))
	}
}
