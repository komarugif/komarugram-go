// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"container/heap"
	"time"
)

// Clock is the time an engine keeps: its timers, the deferred tasks, the
// budgets' windows, the haptics' and the requests' rules, and the widget's
// performance.now. What a task costs is measured on the wall clock all the
// same: a test's clock keeps the order of things, not what they cost.
type Clock interface {
	// Now is the time since the clock's origin.
	Now() time.Duration
	// AfterFunc calls f, on a goroutine of its own, once d has passed; stop
	// keeps it from being called, and reports whether it did.
	AfterFunc(d time.Duration, f func()) (stop func() bool)
}

type systemClock struct{ origin time.Time }

func (c systemClock) Now() time.Duration { return time.Since(c.origin) }

func (systemClock) AfterFunc(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }

// scheduled is a call the engine made for later, on its own goroutine.
type scheduled struct {
	at       time.Duration // on the engine's clock
	seq      uint64
	f        func()
	index    int
	canceled bool
}

// timers are an engine's calls for later, in the order of their times and,
// at one time, of their making: setTimeout(f, 0) then setTimeout(g, 0) runs f
// first. One timer of the clock waits for the first of them. The engine's
// goroutine only.
type timers struct {
	queue     timerHeap
	seq       uint64
	armedAt   time.Duration
	stopArmed func() bool
}

type timerHeap []*scheduled

func (h timerHeap) Len() int { return len(h) }
func (h timerHeap) Less(i, j int) bool {
	return h[i].at < h[j].at || h[i].at == h[j].at && h[i].seq < h[j].seq
}
func (h timerHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index, h[j].index = i, j
}
func (h *timerHeap) Push(x any) {
	s := x.(*scheduled)
	s.index = len(*h)
	*h = append(*h, s)
}
func (h *timerHeap) Pop() any {
	old := *h
	s := old[len(old)-1]
	old[len(old)-1] = nil
	s.index = -1
	*h = old[:len(old)-1]
	return s
}

// after has the engine call f in d.
func (e *Engine) after(d time.Duration, f func()) *scheduled {
	t := &e.timers
	t.seq++
	s := &scheduled{at: e.clock.Now() + max(0, d), seq: t.seq, f: f}
	heap.Push(&t.queue, s)
	e.armTimers()
	return s
}

// cancel keeps s from being called.
func (e *Engine) cancel(s *scheduled) {
	if s == nil || s.canceled {
		return
	}
	s.canceled = true
	if s.index >= 0 {
		heap.Remove(&e.timers.queue, s.index)
	}
}

// armTimers has the clock wake the engine for the first timer.
func (e *Engine) armTimers() {
	t := &e.timers
	if len(t.queue) == 0 {
		return
	}
	first := t.queue[0].at
	if t.stopArmed != nil && t.armedAt <= first {
		return
	}
	if t.stopArmed != nil {
		t.stopArmed()
	}
	t.armedAt = first
	t.stopArmed = e.clock.AfterFunc(first-e.clock.Now(), func() { e.post(e.fireTimers) })
}

// fireTimers calls the timers that are due, in order. Those they set for
// now wait for the next call: what was queued meanwhile, an event, goes
// first.
func (e *Engine) fireTimers() {
	t := &e.timers
	t.stopArmed = nil
	var due []*scheduled
	for now := e.clock.Now(); len(t.queue) > 0 && t.queue[0].at <= now; {
		due = append(due, heap.Pop(&t.queue).(*scheduled))
	}
	for _, s := range due {
		if !s.canceled {
			s.canceled = true
			s.f()
		}
	}
	e.armTimers()
}

// clearTimers drops every timer.
func (e *Engine) clearTimers() {
	t := &e.timers
	for _, s := range t.queue {
		s.canceled = true
		s.index = -1
	}
	t.queue = nil
	if t.stopArmed != nil {
		t.stopArmed()
		t.stopArmed = nil
	}
}
