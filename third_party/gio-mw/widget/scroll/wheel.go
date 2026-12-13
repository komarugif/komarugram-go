// SPDX-License-Identifier: Unlicense OR MIT

package scroll

import (
	"math"
	"time"

	"gio-mw/token"
)

// The wheel's animation is Chromium's: ScrollOffsetAnimationCurve of the
// ease-in-out kind with the inverse-delta duration, which Chrome scrolls a
// wheel's notches by on Linux, X11 and Wayland alike
// (cc/animation/scroll_offset_animation_curve.cc). Chrome 159, measured
// live, and this port differ by at most 2 pixels for a notch and 18 for
// five notches 30 ms apart (wheel_test.go, docs/SCROLLING.md).
var wheelEasing = token.Easing{X1: 0.42, Y1: 0, X2: 0.58, Y2: 1}

const (
	// A distance up to wheelRampStart Dp scrolls over wheelLongest, one
	// from wheelRampEnd over wheelShortest, and the ones between over a
	// time between, linearly: the more the wheel turned, the faster.
	wheelRampStart = 120
	wheelRampEnd   = 480
	wheelLongest   = 200 * time.Millisecond
	wheelShortest  = 100 * time.Millisecond

	// wheelEpsilon is a distance, in pixels, too small to animate.
	wheelEpsilon = 0.01
	// wheelVelocityBound makes a retarget no longer than the time the
	// scrolling would take to cover the new distance at its present
	// velocity, times this: a fast scrolling with little left to go does
	// not slow down to start over.
	wheelVelocityBound = 2.5
)

// wheelDuration is how long the wheel's animation takes to scroll by
// distance pixels at pxPerDp pixels a Dp.
func wheelDuration(distance, pxPerDp float32) time.Duration {
	dp := math.Abs(float64(distance))
	if pxPerDp > 0 {
		dp /= float64(pxPerDp)
	}
	f := (dp - wheelRampStart) / (wheelRampEnd - wheelRampStart)
	f = min(max(f, 0), 1)
	return wheelLongest - time.Duration(f*float64(wheelLongest-wheelShortest))
}

// wheelCurve is the wheel's animation. Positions are pixels from where
// the list was when it started. A wheel notch that comes while it runs
// moves its target on, and starts a segment that goes on at the velocity
// the list moves at.
type wheelCurve struct {
	active bool
	// The segment: from where to where, when it started and how long it
	// takes, and its easing.
	from, to float32
	start    time.Time
	duration time.Duration
	easing   token.Easing
	// applied is where the list was moved to.
	applied float32
}

// finished tells whether the animation is at its target at now.
func (c *wheelCurve) finished(now time.Time) bool {
	return c.duration <= 0 || !now.Before(c.start.Add(c.duration))
}

// value is the position at now.
func (c *wheelCurve) value(now time.Time) float32 {
	if c.finished(now) {
		return c.to
	}
	p := float64(now.Sub(c.start)) / float64(c.duration)
	return c.from + (c.to-c.from)*float32(c.easing.Ease(p))
}

// velocity is how fast the position changes at now, in pixels a second.
func (c *wheelCurve) velocity(now time.Time) float64 {
	if c.finished(now) {
		return 0
	}
	p := float64(now.Sub(c.start)) / float64(c.duration)
	return c.easing.Slope(p) * float64(c.to-c.from) / c.duration.Seconds()
}

// add scrolls distance pixels more, from now.
func (c *wheelCurve) add(now time.Time, distance, pxPerDp float32) {
	if !c.active {
		*c = wheelCurve{
			active:   true,
			to:       distance,
			start:    now,
			duration: wheelDuration(distance, pxPerDp),
			easing:   wheelEasing,
		}
		return
	}
	if math.Abs(float64(distance)) < wheelEpsilon {
		return
	}
	target := c.to + distance
	current := c.value(now)
	left := target - current
	velocity := c.velocity(now)
	c.from, c.to, c.start = current, target, now
	if math.Abs(float64(left)) < wheelEpsilon {
		c.duration = 0
		return
	}
	duration := wheelDuration(left, pxPerDp)
	if math.Abs(velocity) >= wheelEpsilon {
		// Moving the other way, the bound does not apply.
		if bound := float64(left) / velocity * wheelVelocityBound; bound >= 0 {
			duration = min(duration, time.Duration(bound*float64(time.Second)))
		}
	}
	if duration < 10*time.Millisecond {
		c.duration = 0
		return
	}
	c.duration = duration
	// The segment starts at the velocity the list moves at: the first
	// control point's slope is that velocity, in progress a progress.
	slope := velocity * duration.Seconds() / float64(left)
	slope = min(max(slope, -1000), 1000)
	c.easing = token.Easing{X1: wheelEasing.X1, Y1: wheelEasing.X1 * slope, X2: wheelEasing.X2, Y2: wheelEasing.Y2}
}
