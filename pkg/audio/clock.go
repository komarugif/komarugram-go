// SPDX-License-Identifier: Unlicense OR MIT

package audio

import (
	"sync"
	"time"
)

const (
	// clockWindow is how long the clock looks for the least it was behind
	// the output, before it sets its rate by it.
	clockWindow = 2 * time.Second
	// clockSteer is the most the rate is changed by: what is seen and heard
	// of it is nothing, and clocks differ by far less.
	clockSteer = 0.01
	// clockBehind is the farthest behind the output the clock may be, in
	// frames: no output holds more.
	clockBehind = Rate
)

// clock tells which frame of what the output took is being heard. An output
// takes sound in pieces, and then none until it needs the next: Android's
// took 130 ms at once and more. The count of what it took stands still and
// jumps, and a video that followed it showed 7 pictures a second. The clock
// runs on with the time instead, never past what was taken: it stops where
// the output does, for want of sound say.
//
// It stays as far behind the output as it was at first, which is what the
// output holds, so that the time of the system and that of the sound's
// device do not part over a long video.
type clock struct {
	// now is time.Now, or a test's.
	now func() time.Time

	mu      sync.Mutex
	running bool
	last    time.Time
	// at is the frame being heard, counted as the pump counts what it gave.
	at float64
	// rate is how fast it runs, 1 as the time does.
	rate float64
	// low is the least it was behind the output since windowed; base is the
	// first such, once based is set.
	low, base float64
	windowed  time.Time
	based     bool
}

func newClock() *clock { return &clock{now: time.Now, rate: 1} }

// heard is the frame being heard, when the output took the frames up to
// taken, and those from start on since the sound was last moved.
func (c *clock) heard(taken, start int64) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.advance(taken, start)
	return int64(c.at)
}

// run starts the clock or stops it, as the sound plays or pauses.
func (c *clock) run(running bool, taken, start int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.advance(taken, start)
	c.running = running
	c.afresh()
}

// end moves the clock to the end of a sound all of which was taken.
func (c *clock) end(taken int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.running = false
	c.at = max(c.at, float64(taken))
}

// afresh forgets how far behind the output the clock was. c.mu is held.
func (c *clock) afresh() {
	c.last, c.windowed = c.now(), c.now()
	c.rate, c.low, c.based = 1, clockBehind, false
}

// advance brings the clock to now. c.mu is held.
func (c *clock) advance(taken, start int64) {
	if c.at < float64(start) {
		// The sound was moved: what is heard next is taken after it.
		c.at = float64(start)
		c.afresh()
	}
	if !c.running {
		return
	}
	now := c.now()
	next := c.at + now.Sub(c.last).Seconds()*Rate*c.rate
	c.last = now
	// taken may be told short, while the output reads: the clock waits then,
	// and does not go back.
	c.at = max(c.at, min(next, float64(taken)), float64(taken)-clockBehind)
	c.low = min(c.low, max(0, float64(taken)-c.at))
	if now.Sub(c.windowed) < clockWindow {
		return
	}
	if !c.based {
		c.base, c.based = c.low, true
	}
	drift := (c.low - c.base) / (Rate * clockWindow.Seconds())
	c.rate = 1 + min(max(drift, -clockSteer), clockSteer)
	c.low, c.windowed = clockBehind, now
}
