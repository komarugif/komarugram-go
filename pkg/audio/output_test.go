// SPDX-License-Identifier: Unlicense OR MIT

package audio

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"komarugram/internal/testenv"
	"komarugram/pkg/program"
)

// fakeDevice records what the keeper asks of the output.
type fakeDevice struct {
	mu    sync.Mutex
	calls []string
	// panics makes the next Resume panic, and fails the next that many
	// Resumes fail.
	panics bool
	fails  int
}

func (d *fakeDevice) Suspend() error { d.record("suspend"); return nil }
func (d *fakeDevice) Resume() error {
	d.mu.Lock()
	panics, fails := d.panics, d.fails > 0
	d.panics = false
	if fails {
		d.fails--
	}
	d.mu.Unlock()
	if panics {
		panic("the output failed")
	}
	if fails {
		d.record("failed")
		return errors.New("no sound server")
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
	d       time.Duration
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
		if d != idleRelease && (d < retryDelay || d > retryDelay<<(maxRetries-1)) {
			t.Errorf("a timer of %v", d)
		}
		ft := &fakeTimer{d: d, f: f}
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

// A Resume that fails is not taken for done: it is tried again later, after
// longer each time, until it succeeds, and a few times only; the next sound
// tries again.
func TestOutputRetriesAFailedResume(t *testing.T) {
	k, dev, timers := newTestKeeper(t)
	dev.fails = 2
	k.hold(1)
	waitFor(t, "a retry", func() bool { return timers.pending() == 1 })
	if k.applied {
		t.Fatal("a failed Resume taken for done")
	}
	if d := timers.next(); d != retryDelay {
		t.Fatalf("first retry after %v", d)
	}
	timers.fire(false)
	waitFor(t, "a second retry", func() bool { return timers.pending() == 1 })
	if d := timers.next(); d != 2*retryDelay {
		t.Fatalf("second retry after %v", d)
	}
	timers.fire(false)
	settle(t, k)
	if got := dev.log(); got != "failed failed resume" {
		t.Fatalf("%q", got)
	}

	// A server that stays gone is asked maxRetries more times, then no more.
	k, dev, timers = newTestKeeper(t)
	dev.fails = 1 << 20
	k.hold(1)
	for i := range maxRetries {
		waitFor(t, "a retry", func() bool { return timers.pending() == 1 })
		if d := timers.next(); d != retryDelay<<i {
			t.Fatalf("retry %d after %v", i+1, d)
		}
		timers.fire(false)
	}
	waitFor(t, "the last try", func() bool { return strings.Count(dev.log(), "failed") == maxRetries+1 })
	time.Sleep(10 * time.Millisecond)
	if timers.pending() != 0 || strings.Count(dev.log(), "failed") != maxRetries+1 {
		t.Fatalf("tried on: %q, %d timers", dev.log(), timers.pending())
	}
	// The sound ends and the next starts: the output is tried again.
	dev.mu.Lock()
	dev.fails = 0
	dev.mu.Unlock()
	k.hold(-1)
	timers.fire(false)
	k.hold(1)
	settle(t, k)
	if !strings.HasSuffix(dev.log(), "failed resume") {
		t.Fatalf("the next sound: %q", dev.log())
	}
}

// next is how long the pending timer runs.
func (ts *fakeTimers) next() time.Duration {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for _, ft := range ts.started {
		ft.mu.Lock()
		stopped, d := ft.stopped, ft.d
		ft.mu.Unlock()
		if !stopped {
			return d
		}
	}
	return 0
}

// waitFor waits for what the keeper's goroutine does.
func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no", what)
		}
	}
}

// The output's stream is deleted half a second after the sound ended, so
// that the desktop sees the client play nothing, and a new one plays the
// next sound.
func TestOutputLetsGoOfTheStreamWhenIdle(t *testing.T) {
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
	// The sound goes on until the test has seen its stream: pactl may take
	// longer on a busy machine than a short one and idleRelease last.
	sound := &toldToEnd{}
	p, err := Play(sound)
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
	// The sound ends, and half a second later the stream is gone.
	sound.end.Store(true)
	corked("")
	sound.end.Store(false)
	p.Resume()
	corked("no")
}

// toldToEnd is silence that ends when it is told to.
type toldToEnd struct {
	countingSource
	end atomic.Bool
}

func (s *toldToEnd) Read(pcm []Frame) (int, error) {
	if s.end.Load() {
		return 0, io.EOF
	}
	return s.countingSource.Read(pcm)
}

// The output plays at its rate after it was let go of and held again many
// times: the PulseAudio stream once resumed with Stop and Start, and the
// client then sent the server many times what it played, which skipped
// through the sound as if played fast.
func TestOutputKeepsItsRateOverIdles(t *testing.T) {
	testenv.Integration(t, "plays on the system's sound output for seconds")
	if _, err := open(); err != nil {
		t.Skip("no sound output:", err)
	}
	src := &countingSource{}
	p, err := Play(src)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetVolume(0)
	for range 8 {
		p.Pause()
		time.Sleep(idleRelease + 200*time.Millisecond)
		p.Resume()
		time.Sleep(300 * time.Millisecond)
	}
	from, start := src.Position(), time.Now()
	time.Sleep(1500 * time.Millisecond)
	rate := float64(src.Position()-from) / time.Since(start).Seconds() / Rate
	if rate < 0.7 || rate > 1.4 {
		t.Fatalf("the sound plays at %.2f times its rate after idles", rate)
	}
}

// countingSource is endless silence that counts the frames read of it.
type countingSource struct {
	mu  sync.Mutex
	pos int64
}

func (s *countingSource) Read(pcm []Frame) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(pcm)
	s.pos += int64(len(pcm))
	return len(pcm), nil
}

func (s *countingSource) SeekSample(pos int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pos = pos
	return nil
}

func (s *countingSource) Position() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pos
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
