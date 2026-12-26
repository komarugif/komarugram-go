// SPDX-License-Identifier: Unlicense OR MIT

package audio

import (
	"math"
	"testing"
	"time"
)

// pieces is an output that takes piece frames at once, two pieces at first,
// and the next each time it played one, at rate of its own.
type pieces struct {
	piece int64
	rate  float64
}

func (o pieces) taken(t time.Duration) int64 {
	return o.piece * (2 + int64(t.Seconds()*Rate*o.rate)/o.piece)
}

// testClock is a clock running on a time of the test's.
func testClock() (*clock, *time.Duration) {
	t := new(time.Duration)
	c := newClock()
	c.now = func() time.Time { return time.Unix(0, 0).Add(*t) }
	c.run(true, 0, 0)
	return c, t
}

// What is heard goes on evenly while the output takes a piece at a time: a
// video that follows it showed only the picture at the end of each piece.
func TestClockIsEvenBetweenPieces(t *testing.T) {
	c, now := testClock()
	out := pieces{piece: Rate * 130 / 1000, rate: 1}
	const frame = 10 * time.Millisecond
	last := int64(0)
	for ; *now < 10*time.Second; *now += frame {
		at := c.heard(out.taken(*now), 0)
		if step := at - last; *now > 0 && math.Abs(float64(step)-Rate/100) > 5 {
			t.Fatalf("%v: a step of %d frames in %v", *now, step, frame)
		}
		last = at
	}
}

// The clock does not run ahead of an output that takes no more, nor part from
// one whose device is a little faster or slower than the system's time.
func TestClockFollowsTheOutput(t *testing.T) {
	c, now := testClock()
	for ; *now < time.Second; *now += 10 * time.Millisecond {
		if at := c.heard(5000, 0); at > 5000 {
			t.Fatalf("heard %d of 5000 frames", at)
		}
	}
	if at := c.heard(5000, 0); at != 5000 {
		t.Fatalf("stopped at %d of 5000", at)
	}
	for _, rate := range []float64{0.9995, 1.0005} {
		c, now := testClock()
		out := pieces{piece: Rate * 130 / 1000, rate: rate}
		for ; *now < time.Hour; *now += 40 * time.Millisecond {
			at := c.heard(out.taken(*now), 0)
			if off := float64(at)/Rate - now.Seconds()*rate; math.Abs(off) > 0.06 {
				t.Fatalf("a device of rate %v: %.3f s off after %v", rate, off, *now)
			}
		}
	}
}

// A pause stops the clock, however long, and a move of the sound takes it
// along at once.
func TestClockPausesAndMoves(t *testing.T) {
	c, now := testClock()
	*now = 100 * time.Millisecond
	c.run(false, 20000, 0)
	*now += time.Hour
	if at := c.heard(20000, 0); at != Rate/10 {
		t.Fatalf("paused at %d", at)
	}
	c.run(true, 20000, 0)
	*now += 100 * time.Millisecond
	if at := c.heard(20000, 0); at != Rate/5 {
		t.Fatalf("played on to %d", at)
	}
	if at := c.heard(20000, 20000); at != 20000 {
		t.Fatalf("after the move, %d", at)
	}
}

// A sample given is placed where it came from, at any speed of the sound,
// though the source is far past it.
func TestPumpPlacesWhatItGave(t *testing.T) {
	src := Stretch(&ramp{n: 1 << 20})
	src.SetTempo(2)
	p := newPump(src)
	defer p.close()
	buf := make([]Frame, 1000)
	for given := 0; given < Rate; {
		ready(t, p)
		n, err := p.read(buf)
		if err != nil {
			t.Fatal(err)
		}
		given += n
	}
	for _, i := range []int64{0, Rate / 4, Rate / 2, Rate - 1} {
		if at := p.place(i); math.Abs(float64(at-2*i)) > Rate/20 {
			t.Fatalf("sample %d came from %d", i, at)
		}
	}
	p.seek(777)
	if at := p.place(5); at != 777 {
		t.Fatalf("after the move, %d", at)
	}
}
