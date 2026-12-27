// SPDX-License-Identifier: Unlicense OR MIT

package talk

import (
	"sync"

	"komarugram/pkg/opus"
)

// decoder is what jitter needs of the call's codec.
type decoder interface {
	decode(packet []byte) ([]int16, error)
	lost(next []byte, samples int) ([]int16, error)
}

const (
	// The other side's packets wait for those late or out of order, from two
	// frames to ten: as many as the network was late by of late.
	leastWait, mostWait = 2, 10
	// maxWaiting bounds the packets kept, whatever comes.
	maxWaiting = 50
	// maxMadeUp is how many frames in a row are made up for lost ones before
	// there is silence.
	maxMadeUp = 5
	// calm is how many frames without a late one make the wait shorter.
	calm = 500
)

// jitter puts the packets of the other side in order, and makes an even sound
// of them.
type jitter struct {
	dec decoder

	mu      sync.Mutex
	waiting map[uint16][]byte
	// next is the packet to play, once started.
	next    uint16
	started bool
	wait    int
	madeUp  int
	good    int // frames since the last that was late
	// lost is the share of the latest frames that never came, and bad whether
	// that is much.
	lost float64
	bad  bool
	rest []int16
}

func newJitter(dec decoder) *jitter {
	return &jitter{dec: dec, waiting: map[uint16][]byte{}, wait: leastWait + 1}
}

// put takes a packet by its number.
func (j *jitter) put(seq uint16, packet []byte) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(packet) == 0 {
		return
	}
	if j.started {
		behind := int16(seq - j.next)
		switch {
		case behind < -maxWaiting || behind > maxWaiting:
			// Another stream of numbers: it starts anew.
			clear(j.waiting)
			j.started = false
		case behind < 0:
			// Its turn is over. The next ones are waited for longer.
			j.wait = min(j.wait+1, mostWait)
			j.good = 0
			return
		}
	}
	if len(j.waiting) < maxWaiting {
		j.waiting[seq] = packet
	}
}

// first is the earliest number waiting.
func (j *jitter) first() uint16 {
	var first uint16
	any := false
	for seq := range j.waiting {
		if !any || int16(seq-first) < 0 {
			first, any = seq, true
		}
	}
	return first
}

// read fills pcm with the sound that is next, and reports whether any of it
// is the other side's.
func (j *jitter) read(pcm []int16) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	heard := false
	for len(pcm) > 0 {
		if len(j.rest) == 0 {
			j.rest = j.frame()
			if j.rest == nil {
				clear(pcm)
				return heard
			}
		}
		heard = true
		n := copy(pcm, j.rest)
		pcm, j.rest = pcm[n:], j.rest[n:]
	}
	return heard
}

// count notes a frame that came or did not. The latest hundred weigh most.
func (j *jitter) count(came bool) {
	j.lost *= 0.99
	if !came {
		j.lost += 0.01
	}
	j.bad = j.lost > 0.08 || j.bad && j.lost > 0.03
}

func (j *jitter) weak() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.bad
}

// frame is the next frame, or nil for silence.
func (j *jitter) frame() []int16 {
	if !j.started {
		if len(j.waiting) < j.wait {
			return nil
		}
		j.next, j.started, j.madeUp = j.first(), true, 0
	}
	if len(j.waiting) > j.wait+3 {
		// The other side's clock is faster, or a burst came: one is skipped,
		// so as not to lag behind for the rest of the call.
		delete(j.waiting, j.next)
		j.next++
	}
	packet, ok := j.waiting[j.next]
	if ok {
		delete(j.waiting, j.next)
		j.next++
		j.madeUp = 0
		j.count(true)
		if j.good++; j.good >= calm {
			j.good, j.wait = 0, max(j.wait-1, leastWait)
		}
		if pcm, err := j.dec.decode(packet); err == nil {
			return pcm
		}
		return nil
	}
	if j.madeUp++; j.madeUp > maxMadeUp {
		// The other side sends nothing: the wait starts again with the next.
		j.started = false
		return nil
	}
	pcm, err := j.dec.lost(j.waiting[j.next+1], opus.CallFrame)
	if len(j.waiting) > 0 {
		j.count(false)
		j.next++ // lost; without any after it, it may only be late
	}
	if err != nil {
		return nil
	}
	return pcm
}
