// SPDX-License-Identifier: Unlicense OR MIT

package talk

import (
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
)

const (
	// lateVideo is how long a packet that is missing is waited for: long
	// enough for it to be asked for and sent again, twice.
	lateVideo = 300 * time.Millisecond
	// askAgain is how soon another key frame is asked for.
	askAgain = 700 * time.Millisecond
	// maxPackets bounds the packets kept, and maxFrameSize a frame.
	maxPackets   = 1024
	maxFrameSize = 1 << 20
)

// frames puts the packets of the other side's video in order, and makes the
// frames of VP8 of them.
type frames struct {
	waiting map[uint16]*rtp.Packet
	next    uint16
	started bool
	// since is when the packet that is next was found missing.
	since time.Time
	// building is the frame its packets so far make.
	building []byte
	begun    bool
	rotation int
	turn     func(*rtp.Packet) (int, bool)
}

// frame is a whole frame, or where one was lost.
type frame struct {
	data     []byte
	rotation int
	lost     bool
}

func newFrames(turn func(*rtp.Packet) (int, bool)) *frames {
	return &frames{waiting: map[uint16]*rtp.Packet{}, turn: turn}
}

// put takes a packet, and returns the frames that are whole by now.
func (f *frames) put(p *rtp.Packet, now time.Time) []frame {
	if len(p.Payload) == 0 {
		// Padding, by which the other side measures the network. Its number
		// counts.
		p = &rtp.Packet{Header: p.Header}
	}
	if !f.started {
		f.next, f.started = p.SequenceNumber, true
	}
	switch behind := int16(p.SequenceNumber - f.next); {
	case behind < -maxPackets || behind > maxPackets:
		// Another stream of numbers.
		clear(f.waiting)
		f.next, f.begun = p.SequenceNumber, false
		f.waiting[p.SequenceNumber] = p
		return append([]frame{{lost: true}}, f.take(now)...)
	case behind < 0:
		return nil
	}
	f.waiting[p.SequenceNumber] = p
	return f.take(now)
}

// take makes frames of the packets in order, and goes past those that do not
// come.
func (f *frames) take(now time.Time) []frame {
	var out []frame
	for len(f.waiting) > 0 {
		p := f.waiting[f.next]
		if p == nil {
			if f.since.IsZero() {
				f.since = now
			}
			if now.Sub(f.since) < lateVideo {
				return out
			}
			for f.waiting[f.next] == nil {
				f.next++
			}
			f.since, f.begun = time.Time{}, false
			out = append(out, frame{lost: true})
			continue
		}
		f.since = time.Time{}
		delete(f.waiting, f.next)
		f.next++
		if done, ok := f.add(p); ok {
			out = append(out, done)
		}
	}
	return out
}

// add adds a packet to the frame being made.
func (f *frames) add(p *rtp.Packet) (frame, bool) {
	if len(p.Payload) == 0 {
		return frame{}, false
	}
	var part codecs.VP8Packet
	if _, err := part.Unmarshal(p.Payload); err != nil {
		f.begun = false
		return frame{}, false
	}
	if part.S == 1 && part.PID == 0 {
		f.building, f.begun = f.building[:0], true
	}
	if degrees, ok := f.turn(p); ok {
		f.rotation = degrees
	}
	if !f.begun || len(f.building)+len(part.Payload) > maxFrameSize {
		f.begun = false
		return frame{}, false
	}
	f.building = append(f.building, part.Payload...)
	if !p.Marker {
		return frame{}, false
	}
	f.begun = false
	return frame{data: append([]byte(nil), f.building...), rotation: f.rotation}, true
}
