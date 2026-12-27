// SPDX-License-Identifier: Unlicense OR MIT

package talk

import (
	"math"
	"sync"
)

// echo keeps the other side from hearing itself through this side's speaker
// and microphone. It cancels nothing: an echo rises and falls as the speaker
// did a moment before, and while the microphone does so, and is no louder than
// an echo was, it is turned down. Where the system cancels the echo itself, or
// with headphones, the microphone does not follow the speaker, and is left
// alone. With loud speakers the two sides are not both heard at once.
type echo struct {
	mu sync.Mutex
	// played are the levels of the latest frames of the speaker, the last at
	// the end.
	played [echoDelay + 3]float64
	// ways are what the two had in common at each delay.
	ways [echoDelay + 1]common
	gain float64
}

// common are the running sums of two levels, from which how alike they are.
type common struct{ n, p, h, pp, hh, ph float64 }

const (
	// echoDelay is the longest way from the speaker to the microphone, with
	// all the buffers on it: half a second, in frames.
	echoDelay = 25
	// memory is what is left of the sums with each frame: they are of the
	// last four seconds, over which two people who talk have nothing in
	// common at any delay.
	memory = 0.995
	// quietest is a level nobody hears.
	quietest = 30
	// alikeEnough is the correlation of an echo.
	alikeEnough = 0.65
	// turnedDown is what is left of the microphone under an echo.
	turnedDown = 0.05
)

func newEcho() *echo { return &echo{gain: 1} }

func level(pcm []int16) float64 {
	sum := 0.
	for _, s := range pcm {
		sum += float64(s) * float64(s)
	}
	return math.Sqrt(sum / float64(max(len(pcm), 1)))
}

// play notes a frame of the speaker.
func (e *echo) play(pcm []int16) {
	l := level(pcm)
	e.mu.Lock()
	defer e.mu.Unlock()
	copy(e.played[:], e.played[1:])
	e.played[len(e.played)-1] = l
}

// clean turns down pcm, a frame of the microphone, where it is an echo.
func (e *echo) clean(pcm []int16) {
	l := level(pcm)
	e.mu.Lock()
	want := 1.
	if delay, share, ok := e.compare(l); ok {
		// The delay moves by a frame or two, as the buffers fill.
		at := len(e.played) - 1 - delay
		loudest := 0.
		for i := max(at-2, 0); i <= min(at+2, len(e.played)-1); i++ {
			loudest = max(loudest, e.played[i])
		}
		if l < 2*share*loudest+2*quietest {
			want = turnedDown
		}
	}
	from := e.gain
	// Down at once, and up over a few frames.
	if want < from {
		e.gain = want
	} else {
		e.gain += (want - from) * 0.4
	}
	to := e.gain
	e.mu.Unlock()
	if from > 0.99 && to > 0.99 {
		return
	}
	for i := range pcm {
		pcm[i] = int16(float64(pcm[i]) * (from + (to-from)*float64(i)/float64(len(pcm))))
	}
}

// compare adds the microphone's level, and finds the delay at which it follows
// the speaker best and the share it hears, if it does. e.mu is held.
func (e *echo) compare(heard float64) (delay int, share float64, ok bool) {
	best := alikeEnough
	for d := range e.ways {
		c, p := &e.ways[d], e.played[len(e.played)-1-d]
		for _, sum := range []struct {
			of  *float64
			add float64
		}{{&c.n, 1}, {&c.p, p}, {&c.h, heard}, {&c.pp, p * p}, {&c.hh, heard * heard}, {&c.ph, p * heard}} {
			*sum.of = *sum.of*memory + sum.add
		}
		pp, hh, ph := c.pp-c.p*c.p/c.n, c.hh-c.h*c.h/c.n, c.ph-c.p*c.h/c.n
		// A second at least, of a speaker that is heard and rises and falls.
		if c.n < 50 || pp < quietest*quietest*c.n || hh <= 0 {
			continue
		}
		if alike := ph / math.Sqrt(pp*hh); alike > best {
			best, delay, share, ok = alike, d, ph/pp, true
		}
	}
	return delay, share, ok
}
