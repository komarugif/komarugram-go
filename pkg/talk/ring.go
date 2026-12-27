// SPDX-License-Identifier: Unlicense OR MIT

package talk

import (
	"math"
	"sync"

	"komarugram/pkg/audio"
)

// Ring plays, until stop is called, what is heard before a call is answered:
// for a call that comes in two soft notes, and for one made the tone of a
// telephone that rings. A machine without an output rings silently.
func Ring(incoming bool) (stop func()) {
	at := 0
	l, err := audio.PlayLive(func(pcm []int16) {
		for i := range pcm {
			pcm[i] = ringing(at, incoming)
			at++
		}
	})
	if err != nil {
		return func() {}
	}
	return sync.OnceFunc(l.Close)
}

// ringing is sample at of the ring.
func ringing(at int, incoming bool) int16 {
	second := float64(at%(4*audio.Rate)) / audio.Rate
	if !incoming {
		// 425 Hz for a second in four.
		if second >= 1 {
			return 0
		}
		return int16(2500 * edge(second, 1) * math.Sin(2*math.Pi*425*second))
	}
	// Two notes, twice, in the first two seconds of four.
	if second >= 2 {
		return 0
	}
	into := math.Mod(second, 1)
	pitch, long := 659.26, 0.35
	if into >= long {
		into, pitch, long = into-long, 880, 0.5
	}
	if into >= long {
		return 0
	}
	wave := math.Sin(2*math.Pi*pitch*into) + 0.3*math.Sin(4*math.Pi*pitch*into)
	return int16(6000 * edge(into, long) * math.Exp(-3*into) * wave)
}

// edge lets a note of long seconds come and go without a click.
func edge(at, long float64) float64 { return min(1, at/0.01, max(0, (long-at)/0.03)) }
