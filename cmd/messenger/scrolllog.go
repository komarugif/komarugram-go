// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"fmt"
	"os"
	"runtime"
	"sync"
	"time"

	"gio-mw/widget/scroll"
)

// logScroll writes every scroll event the lists receive to the file at
// path, one line each, and every frame in which a list moves, for
// measuring what a wheel notch and a touchpad gesture send on each
// platform and the curve a list scrolls by. The header tells the platform;
// each event, the window's scale.
func logScroll(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	session := os.Getenv("XDG_SESSION_TYPE")
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		session += " WAYLAND_DISPLAY"
	}
	if os.Getenv("DISPLAY") != "" {
		session += " DISPLAY"
	}
	fmt.Fprintf(f, "# %s/%s session=%q wheel scale %g touchpad scale %g continuous scale %g\n", runtime.GOOS, runtime.GOARCH, session, scroll.WheelScale, scroll.TouchpadScale, scroll.ContinuousScale)
	fmt.Fprintln(f, "# E, since start (ms), since previous event (ms), event time (ms), scroll x, scroll y, modifiers, wheel, continuous, distance (px), applied, window scale (px/dp)")
	fmt.Fprintln(f, "# F, since start (ms) of the frame, pixels the list moved by in it, list")
	var mu sync.Mutex
	start := time.Now()
	var last time.Time
	ms := func(t time.Time) float64 { return float64(t.Sub(start).Microseconds()) / 1000 }
	scroll.Trace = func(t scroll.TraceEvent) {
		mu.Lock()
		defer mu.Unlock()
		now := time.Now()
		gap := 0.0
		if !last.IsZero() {
			gap = float64(now.Sub(last).Microseconds()) / 1000
		}
		last = now
		applied := "animated"
		if t.Precise {
			applied = "at once"
		}
		e := t.Event
		// Each line is written at once, so that nothing is lost when the
		// client is killed.
		fmt.Fprintf(f, "E\t%.3f\t%.3f\t%d\t%g\t%g\t%v\t%v\t%v\t%g\t%s\t%g\n", ms(now), gap, e.Time.Milliseconds(), e.Scroll.X, e.Scroll.Y, e.Modifiers, e.Wheel, e.Continuous, t.Distance, applied, t.PxPerDp)
	}
	scroll.TraceFrame = func(l *scroll.List, now time.Time, moved int) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(f, "F\t%.3f\t%d\t%p\n", ms(now), moved, l)
	}
	return nil
}
