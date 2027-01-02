// SPDX-License-Identifier: Unlicense OR MIT

package testenv

import (
	"runtime"
	"runtime/metrics"
	"testing"
	"time"
)

// Stops collects garbage over and over, as the frames of a window have it, and has
// the test fail if the program did not stop for it at once: every window stands
// still while it is waited for. What it returns ends it, and tells.
func Stops(t testing.TB) func() {
	t.Helper()
	read := func() *metrics.Float64Histogram {
		s := []metrics.Sample{{Name: "/sched/pauses/stopping/gc:seconds"}}
		metrics.Read(s)
		return s[0].Value.Float64Histogram()
	}
	before := read()
	end, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		for {
			select {
			case <-end:
				return
			case <-time.After(50 * time.Millisecond):
				runtime.GC()
			}
		}
	}()
	return func() {
		close(end)
		<-ended
		after := read()
		worst := 0.0
		for i, n := range after.Counts {
			if n > before.Counts[i] {
				worst = after.Buckets[i]
			}
		}
		t.Logf("stopped within %.0f ms", worst*1000)
		if worst > .15 {
			t.Errorf("the program stood still for %.0f ms", worst*1000)
		}
	}
}
