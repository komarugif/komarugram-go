// SPDX-License-Identifier: Unlicense OR MIT

package audio

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"komarugram/internal/testenv"
	"komarugram/pkg/program"
)

// fakeDevice records what the keeper asks of the output.
type fakeDevice struct {
	mu    sync.Mutex
	calls []string
	// panics makes the next Resume panic.
	panics bool
}

func (d *fakeDevice) Suspend() error { d.record("suspend"); return nil }
func (d *fakeDevice) Resume() error {
	d.mu.Lock()
	panics := d.panics
	d.panics = false
	d.mu.Unlock()
	if panics {
		panic("the output failed")
	}
	d.record("resume")
	return nil
}

func (d *fakeDevice) record(call string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, call)
}

func (d *fakeDevice) log() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(d.calls, " ")
}

// fakeTimers are the keeper's timers, on the test's clock: they fire when
// the test says.
type fakeTimers struct {
	mu      sync.Mutex
	started []*fakeTimer
}

type fakeTimer struct {
	mu      sync.Mutex
	f       func()
	stopped bool
}

func (t *fakeTimer) Stop() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	was := !t.stopped
	t.stopped = true
	return was
}

func (ts *fakeTimers) after(t *testing.T) func(time.Duration, func()) stopper {
	return func(d time.Duration, f func()) stopper {
		if d != idleRelease {
			t.Errorf("a timer of %v", d)
		}
		ft := &fakeTimer{f: f}
		ts.mu.Lock()
		ts.started = append(ts.started, ft)
		ts.mu.Unlock()
		return ft
	}
}

// fire runs the timers not stopped, and the stopped ones too when late is
// set, as a timer that fired as it was stopped does.
func (ts *fakeTimers) fire(late bool) {
	ts.mu.Lock()
	started := ts.started
	ts.started = nil
	ts.mu.Unlock()
	for _, ft := range started {
		ft.mu.Lock()
		stopped := ft.stopped
		ft.stopped = true
		ft.mu.Unlock()
		if !stopped || late {
			ft.f()
		}
	}
}

func (ts *fakeTimers) pending() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	n := 0
	for _, ft := range ts.started {
		ft.mu.Lock()
		if !ft.stopped {
			n++
		}
		ft.mu.Unlock()
	}
	return n
}

// settle waits until the keeper's goroutine made the output what was asked
// last.
func settle(t *testing.T, k *keeper) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		k.mu.Lock()
		done := k.held == k.applied && k.running
		k.mu.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the output was not made what was asked")
		}
	}
}

func newTestKeeper(t *testing.T) (*keeper, *fakeDevice, *fakeTimers) {
	dev, timers := &fakeDevice{}, &fakeTimers{}
	return newKeeper(dev, timers.after(t)), dev, timers
}

// The output is held while something plays, and let go of half a second
// after the last sound stopped, not at once; the next sound holds it again.
func TestOutputIsLetGoAfterIdle(t *testing.T) {
	k, dev, timers := newTestKeeper(t)
	k.hold(1)
	settle(t, k)
	if got := dev.log(); got != "resume" {
		t.Fatalf("playing: %q", got)
	}
	k.hold(-1)
	settle(t, k)
	if got := dev.log(); got != "resume" || timers.pending() != 1 {
		t.Fatalf("just stopped: %q, %d timers", got, timers.pending())
	}
	timers.fire(false)
	settle(t, k)
	if got := dev.log(); got != "resume suspend" {
		t.Fatalf("idle: %q", got)
	}
	k.hold(1)
	settle(t, k)
	if got := dev.log(); got != "resume suspend resume" {
		t.Fatalf("playing again: %q", got)
	}
}

// A sound that starts before the half second is over keeps the output: the
// next track of a queue, a seek, the next voice message.
func TestOutputIsKeptAcrossShortGaps(t *testing.T) {
	k, dev, timers := newTestKeeper(t)
	k.hold(1)
	k.hold(-1)
	k.hold(1)
	// A timer that fired as it was stopped lets go of nothing.
	timers.fire(true)
	settle(t, k)
	// Two playbacks, one of which stops: the other holds the output.
	k.hold(1)
	k.hold(-1)
	if timers.pending() != 0 {
		t.Fatal("a timer started while a playback plays")
	}
	settle(t, k)
	if got := dev.log(); got != "resume" {
		t.Fatalf("%q", got)
	}
	k.hold(-1)
	timers.fire(false)
	settle(t, k)
	if got := dev.log(); got != "resume suspend" {
		t.Fatalf("after the last stopped: %q", got)
	}
}

// An output that panics on Resume leaves the keeper working: the panic is
// reported, and the next sound holds the output.
func TestOutputKeeperOutlivesAPanic(t *testing.T) {
	k, dev, timers := newTestKeeper(t)
	dev.panics = true
	k.hold(1)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		k.mu.Lock()
		running := k.running
		k.mu.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the goroutine did not end on the panic")
		}
	}
	k.hold(-1)
	timers.fire(false)
	k.hold(1)
	settle(t, k)
	if got := dev.log(); got != "resume" {
		t.Fatalf("after the panic: %q", got)
	}
}

// The system's sound server sees the client's stream corked once nothing
// has played for a while, and running again when something plays: what
// Plasma's task manager shows its loudspeaker by.
func TestOutputCorksTheStreamWhenIdle(t *testing.T) {
	testenv.Integration(t, "asks PulseAudio for the client's streams")
	if runtime.GOOS != "linux" {
		t.Skip("PulseAudio or PipeWire only")
	}
	if _, err := program.LookPath("pactl"); err != nil {
		t.Skip("no pactl")
	}
	if _, err := open(); err != nil {
		t.Skip("no sound output:", err)
	}
	p, err := Play(&silence{n: Rate / 10})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	corked := func(want string) {
		t.Helper()
		var got string
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			// A playback notices it ended when asked, as the window asks
			// every frame.
			p.Playing()
			if got = streamCorked(t); got == want {
				return
			}
		}
		t.Fatalf("corked %q, want %q", got, want)
	}
	corked("no")
	// The sound ends, and half a second later the stream is corked.
	corked("yes")
	p.Resume()
	corked("no")
}

// streamCorked is what pactl says of the corking of this process's stream:
// "yes", "no", or "" when it has none.
func streamCorked(t *testing.T) string {
	cmd := program.Command("pactl", "list", "sink-inputs")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	pid := fmt.Sprintf("application.process.id = \"%d\"", os.Getpid())
	for _, block := range strings.Split(string(out), "Sink Input #") {
		if !strings.Contains(block, pid) {
			continue
		}
		for _, line := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "Corked:"); ok {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

// holding is how many playbacks hold the output.
func holding() int {
	outputKeeper.mu.Lock()
	defer outputKeeper.mu.Unlock()
	return outputKeeper.playing
}
