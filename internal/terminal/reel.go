// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"context"
	"errors"
	"image"
	"time"
)

// A reel is a picture that moves whose frames go to the terminal one after
// another, each a picture of its own: a video is too large for its frames to be
// side by side in one, and shows from the first that is there.
//
// The terminal keeps them all, for the loop to go round with nothing sent
// anew; or, of a long one, those yet to show alone, with those after coming as
// it plays (PassReel).

// reel is the frames of a picture the terminal has, by their numbers. The
// graphics it is of guard it.
type reel struct {
	frames []uint32
	at     int
	// whole is set once all frames are there, and passing for one that lets go
	// of those shown.
	whole, passing bool
	// held is set for one that stands still at its frame, and wants no more of
	// them, and rested until its first step after that, or of all.
	held, rested bool
	// moved is told as there may be room for more frames.
	moved chan struct{}
}

const (
	// firstFrame is before the numbers of the frames of reels: those of the
	// pictures have to be colors.
	firstFrame = 1 << 24
	// reelAhead is how many frames of a reel that passes wait to be shown.
	reelAhead = 5
	// slowFrame is how long a frame takes on a line that is given a rest after
	// it, as long again: the keys go by the same one.
	slowFrame = 30 * time.Millisecond
	// placeWait is how long the frames of a reel wait for one of the screen to
	// place its pictures.
	placeWait = 100 * time.Millisecond
)

func (r *reel) showing() (uint32, bool) {
	if len(r.frames) == 0 {
		return 0, false
	}
	return r.frames[r.at], true
}

// still reports whether there is nothing in r to move, until it is told.
func (r *reel) still() bool { return r.held || r.whole && len(r.frames) < 2 }

func (r *reel) tell() {
	select {
	case r.moved <- struct{}{}:
	default:
	}
}

// turn goes so many frames on, no farther than there are, and returns those it
// lets go of.
func (r *reel) turn(steps int) (gone []uint32) {
	if len(r.frames) == 0 {
		return nil
	}
	if r.whole {
		r.at = (r.at + steps) % len(r.frames)
		return nil
	}
	// A slow line has it play slower, and skip nothing.
	r.at = min(r.at+steps, len(r.frames)-1)
	if r.passing && r.at > 0 {
		gone = r.frames[:r.at:r.at]
		r.frames, r.at = r.frames[r.at:], 0
		r.tell()
	}
	return gone
}

// turnReels has the reels on the screen go so many steps on, and returns those
// whose picture changed.
func (g *graphics) turnReels(steps int64) map[uint32]bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	turned := map[uint32]bool{}
	seen := map[uint32]bool{}
	for _, o := range g.grid {
		if o.id == 0 || seen[o.id] {
			continue
		}
		seen[o.id] = true
		of := g.sent[o.id]
		if of == nil || of.reel == nil || of.reel.held {
			continue
		}
		// More than a few are of a while nothing moved in.
		n := int(min(max(steps, 1), reelAhead))
		if of.reel.rested {
			// It goes on from the frame it stood at.
			of.reel.rested, n = false, 1
		}
		was, _ := of.reel.showing()
		g.freed = append(g.freed, of.reel.turn(n)...)
		now, _ := of.reel.showing()
		turned[o.id] = now != was
	}
	return turned
}

// OpenReel is a picture that moves, to be shown in cells, with no frames yet:
// those of AddFrame, until EndReel. Free lets go of it, whatever is on its way.
func (s *Screen) OpenReel(cells image.Point) (*Graphic, error) {
	if !s.Graphics() {
		return nil, errors.New("terminal: it shows no pictures")
	}
	g := s.graphics
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil, errClosed
	}
	g.last++
	p := &Graphic{id: g.last, cells: cells, reel: &reel{rested: true, moved: make(chan struct{}, 1)}}
	g.sent[p.id] = p
	return p, nil
}

var errFreed = errors.New("terminal: the picture was let go of")

// AddFrame sends im, the next frame of a reel, all of which are of one size. As
// Upload, it is not for the goroutine that draws.
func (s *Screen) AddFrame(p *Graphic, im image.Image) error {
	err := s.graphics.addFrame(p, im)
	if s.graphics.behind.Swap(false) {
		s.graphics.told()
	}
	return err
}

func (g *graphics) addFrame(p *Graphic, im image.Image) error {
	text, err := packed(im)
	if err != nil {
		return err
	}
	// The frames come close after one another, and one of the screen places
	// nothing while a picture is sent: when it found one on its way, it goes
	// before the next.
	g.reels.Lock()
	defer g.reels.Unlock()
	if !g.holds(p) {
		return errFreed
	}
	select {
	case <-g.caught:
	default:
	}
	g.mu.Lock()
	g.lastFrame++
	id := uint32(firstFrame) + g.lastFrame
	g.mu.Unlock()
	began := time.Now()
	if err := g.send(id, text); err != nil {
		return err
	}
	took := time.Since(began)
	g.mu.Lock()
	kept := g.sent[p.id] == p
	if kept {
		if len(p.reel.frames) == 0 {
			p.pixels = im.Bounds().Size()
		}
		p.reel.frames = append(p.reel.frames, id)
	} else if !g.closed {
		g.freed = append(g.freed, id)
	}
	g.mu.Unlock()
	if !kept {
		return errFreed
	}
	if g.behind.Swap(false) {
		g.told()
		select {
		case <-g.caught:
		case <-time.After(placeWait):
		}
	}
	if took > slowFrame {
		time.Sleep(min(took, time.Second))
	}
	return nil
}

// holds reports whether the terminal is to keep p.
func (g *graphics) holds(p *Graphic) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.closed && g.sent[p.id] == p
}

// EndReel tells that p has all its frames: it goes round from now on.
func (s *Screen) EndReel(p *Graphic) {
	s.graphics.mu.Lock()
	defer s.graphics.mu.Unlock()
	p.reel.whole = true
}

// PassReel has p let go of each frame once it was shown.
func (s *Screen) PassReel(p *Graphic) {
	s.graphics.mu.Lock()
	defer s.graphics.mu.Unlock()
	p.reel.passing = true
}

// HoldReel has p stand still at the frame it shows, or go on from it, and tells
// which one that is, of those the terminal has.
func (s *Screen) HoldReel(p *Graphic, held bool) int {
	s.graphics.mu.Lock()
	defer s.graphics.mu.Unlock()
	p.reel.held, p.reel.rested = held, true
	p.reel.tell()
	return p.reel.at
}

// SeekReel has p show a frame of those the terminal has.
func (s *Screen) SeekReel(p *Graphic, at int) {
	s.graphics.mu.Lock()
	defer s.graphics.mu.Unlock()
	p.reel.at = max(min(at, len(p.reel.frames)-1), 0)
}

// ReelRoom waits, for so long at most, until p needs more frames, and reports
// whether it does: one held does not, nor one that passes with enough of them
// to show. Its error is that of ctx, or of p let go of.
func (s *Screen) ReelRoom(ctx context.Context, p *Graphic, wait time.Duration) (bool, error) {
	g := s.graphics
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		g.mu.Lock()
		kept := !g.closed && g.sent[p.id] == p
		room := !p.reel.held && (!p.reel.passing || len(p.reel.frames)-p.reel.at <= reelAhead)
		g.mu.Unlock()
		switch {
		case ctx.Err() != nil:
			return false, ctx.Err()
		case !kept:
			return false, errFreed
		case room:
			return true, nil
		}
		select {
		case <-p.reel.moved:
		case <-timer.C:
			return false, nil
		case <-ctx.Done():
		}
	}
}
