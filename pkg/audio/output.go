// SPDX-License-Identifier: Unlicense OR MIT

package audio

import (
	"sync"
	"time"

	"komarugram/internal/crash"
)

// idleRelease is how long the output plays silence after the last sound
// stopped before it lets go of the system's stream. Telegram Desktop closes
// its device after as long (kDetachDeviceTimeout, 500 ms, in
// media/audio/media_audio_track.cpp). Soon enough that the desktop sees the
// client stop playing at once, long enough that the next track of a queue,
// the next voice message in a row, or a seek that pauses for a moment do not
// close and open the stream.
//
// A desktop tells whether an application plays sound by its streams: Plasma's
// task manager shows its loudspeaker over an application while any of the
// PulseAudio or PipeWire streams of its process is not corked, and silence
// played counts as playing (docs/README_FULL.md, "Pitfalls").
const idleRelease = 500 * time.Millisecond

// A Suspend or Resume that fails is tried again after retryDelay, then
// after twice as long each time, maxRetries times in all; after that the
// keeper waits for the next sound or silence to ask again. A sound server
// restarting, or a device being switched, fails a call or two; one that
// stays gone is not asked several times a second.
const (
	retryDelay = 500 * time.Millisecond
	maxRetries = 4
)

// device is the output the keeper suspends and resumes: oto's context, which
// deletes the PulseAudio stream on Suspend and stops the WASAPI client
// (third_party/oto/LOCAL_CHANGES.md), or a fake
// in the tests.
type device interface {
	Suspend() error
	Resume() error
}

// stopper is a timer that can be stopped: a *time.Timer, or a test's.
type stopper interface{ Stop() bool }

// keeper holds the output while playbacks play, and lets go of it idleRelease
// after the last one stopped. Holding and letting go are a call to the
// system's sound server that can take as long as the stream's latency (a
// started stream waits until the server plays it), so a goroutine of the
// keeper's makes them, and a playback that starts or stops, on the window's
// goroutine, waits for nothing.
type keeper struct {
	dev device
	// after starts the timer of idleRelease: time.AfterFunc, or a test's.
	after func(time.Duration, func()) stopper
	wake  chan struct{}

	mu sync.Mutex
	// playing counts the playbacks not paused.
	playing int
	// held is whether the output is to be running; applied is what the
	// goroutine made it last.
	held, applied bool
	// idle is the timer that lets go of the output, and idleGen counts the
	// timers started and stopped, for one that fired as it was stopped to do
	// nothing.
	idle    stopper
	idleGen int
	// running is set while the goroutine runs.
	running bool
	// retry is the timer that tries a failed Suspend or Resume again, and
	// retries counts the tries made for what is asked now.
	retry   stopper
	retries int
}

// newKeeper keeps dev, which is suspended.
func newKeeper(dev device, after func(time.Duration, func()) stopper) *keeper {
	return &keeper{dev: dev, after: after, wake: make(chan struct{}, 1)}
}

// realTimer is time.AfterFunc as the keeper takes it.
func realTimer(d time.Duration, f func()) stopper { return time.AfterFunc(d, f) }

// hold counts a playback that starts (delta 1) or stops (-1) playing: the
// first that starts holds the output, at once, and the last that stops lets
// go of it idleRelease later, unless another starts meanwhile.
func (k *keeper) hold(delta int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.playing += delta
	switch {
	case k.playing > 0:
		k.stopIdle()
		if !k.held {
			k.held = true
			k.ask()
		}
	case delta < 0:
		k.stopIdle()
		gen := k.idleGen
		k.idle = k.after(idleRelease, func() { k.release(gen) })
	}
}

// stopIdle stops the timer that lets go of the output. k.mu is held.
func (k *keeper) stopIdle() {
	if k.idle != nil {
		k.idle.Stop()
		k.idle = nil
	}
	k.idleGen++
}

// release lets go of the output, idleRelease after the last playback stopped,
// if the timer gen is still the one that counts.
func (k *keeper) release(gen int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if gen != k.idleGen || k.playing > 0 || !k.held {
		return
	}
	k.idle = nil
	k.held = false
	k.ask()
}

// ask wakes the goroutine for what is asked now, which is tried afresh:
// the tries of a failed Suspend or Resume were for what was asked before.
// k.mu is held.
func (k *keeper) ask() {
	if k.retry != nil {
		k.retry.Stop()
		k.retry = nil
	}
	k.retries = 0
	k.kick()
}

// kick wakes the goroutine, and starts it the first time. k.mu is held.
func (k *keeper) kick() {
	if !k.running {
		k.running = true
		go k.run()
	}
	select {
	case k.wake <- struct{}{}:
	default:
	}
}

// run makes the output what was asked last, each time it is woken: a hold and
// a release asked in a row before it got to them are none.
func (k *keeper) run() {
	defer crash.Recover("audio output", func(*crash.Panic) {
		// The next hold or release starts the goroutine again, and makes
		// the output what is asked then.
		k.mu.Lock()
		k.running = false
		k.mu.Unlock()
	})
	for range k.wake {
		for {
			k.mu.Lock()
			want, applied := k.held, k.applied
			k.mu.Unlock()
			if want == applied {
				break
			}
			var err error
			if want {
				err = k.dev.Resume()
			} else {
				err = k.dev.Suspend()
			}
			k.mu.Lock()
			if err == nil {
				k.applied = want
				k.mu.Unlock()
				continue
			}
			// A failed call leaves the output as it was: it is not taken
			// for done, or the keeper would hold a stream that is not
			// there. It is tried again a while later, a few times, unless
			// something else is asked meanwhile, which wakes the goroutine.
			if k.held == want && k.retry == nil && k.retries < maxRetries {
				delay := retryDelay << k.retries
				k.retries++
				k.retry = k.after(delay, func() {
					k.mu.Lock()
					defer k.mu.Unlock()
					k.retry = nil
					k.kick()
				})
			}
			k.mu.Unlock()
			break
		}
	}
}
