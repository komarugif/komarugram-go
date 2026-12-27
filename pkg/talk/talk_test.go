// SPDX-License-Identifier: Unlicense OR MIT

package talk

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/pion/rtp"

	"komarugram/pkg/opus"
)

// plain is a codec whose packets are the frames' numbers.
type plain struct{ log []int }

func (p *plain) decode(b []byte) ([]int16, error) {
	p.log = append(p.log, int(b[0]))
	return fill(int16(b[0])), nil
}

func (p *plain) lost(next []byte, n int) ([]int16, error) {
	p.log = append(p.log, -1)
	return fill(-1), nil
}

func fill(v int16) []int16 {
	pcm := make([]int16, opus.CallFrame)
	for i := range pcm {
		pcm[i] = v
	}
	return pcm
}

func TestJitter(t *testing.T) {
	c := &plain{}
	j := newJitter(c)
	out := make([]int16, opus.CallFrame)
	put := func(seqs ...uint16) {
		for _, s := range seqs {
			j.put(s, []byte{byte(s + 100)})
		}
	}
	if j.read(out) {
		t.Error("a sound before any packet")
	}
	// Out of order, over the end of the numbers, and 1 never comes.
	put(65535, 0, 65534, 2)
	for range 5 {
		j.read(out)
		put()
	}
	if want := []int{98, 99, 100, -1, 102}; !equal(c.log, want) {
		t.Errorf("played %v, not %v", c.log, want)
	}
	// Nothing more comes: it is made up for a while, and then silent.
	for range 10 {
		j.read(out)
	}
	if out[0] != 0 || len(c.log) != 5+maxMadeUp {
		t.Errorf("%v", c.log)
	}
	// The other side goes on much later.
	c.log = nil
	put(500, 501, 502, 503)
	j.read(out)
	if len(c.log) != 1 || out[0] != int16(byte(600&0xff)) {
		t.Errorf("after a stop: %v", c.log)
	}
	// Whatever comes, what is kept is bounded.
	for s := range uint16(2000) {
		j.put(s, []byte{1})
	}
	if len(j.waiting) > maxWaiting {
		t.Errorf("%d packets kept", len(j.waiting))
	}
}

// A burst does not leave the call lagging.
func TestJitterCatchesUp(t *testing.T) {
	j := newJitter(&plain{})
	out := make([]int16, opus.CallFrame)
	seq := uint16(0)
	for ; seq < 40; seq++ {
		j.put(seq, []byte{1})
	}
	for range 100 {
		j.put(seq, []byte{1})
		seq++
		j.read(out)
	}
	if n := len(j.waiting); n > mostWait {
		t.Errorf("it lags by %d frames", n)
	}
}

func equal(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// voices is how loud someone talking is, frame by frame: syllables of an own
// length and loudness, and pauses.
func voices(frames int, loud float64) []float64 {
	levels := make([]float64, 0, frames+20)
	for len(levels) < frames {
		peak := loud * (0.3 + 0.7*rand.Float64())
		if rand.IntN(4) == 0 {
			peak = 0
		}
		for n, i := 5+rand.IntN(12), 0; i < n; i++ {
			levels = append(levels, peak*math.Sin(math.Pi*(float64(i)+.5)/float64(n)))
		}
	}
	return levels[:frames]
}

func noise(loud float64) []int16 {
	pcm := make([]int16, opus.CallFrame)
	for i := range pcm {
		pcm[i] = int16(loud * (rand.Float64()*2 - 1))
	}
	return pcm
}

func TestEcho(t *testing.T) {
	const frames = 1500
	for _, c := range []struct {
		name        string
		played      float64 // how loud the speaker is
		share       float64 // how much of it the microphone hears
		delay       int     // in frames
		own         float64 // how loud the user is
		least, most float64 // what is left of the microphone's level
	}{
		{"the user alone", 0, 0, 0, 6000, .97, 1.01},
		{"an echo", 9000, .2, 7, 0, 0, .2},
		{"a loud echo, late", 9000, .8, 20, 0, 0, .2},
		{"headphones", 9000, 0, 0, 6000, .9, 1.01},
	} {
		e := newEcho()
		speaker, user := voices(frames, c.played), voices(frames, c.own)
		var in, out float64
		for n := range frames {
			e.play(noise(speaker[n]))
			pcm := noise(user[n] + 40)
			if n >= c.delay {
				for i, s := range noise(speaker[n-c.delay] * c.share) {
					pcm[i] += s
				}
			}
			was := level(pcm)
			e.clean(pcm)
			if n > 100 {
				in += was
				out += level(pcm)
			}
		}
		if left := out / in; left < c.least || left > c.most {
			t.Errorf("%s: %.2f of the microphone is left", c.name, left)
		}
	}
}

// room is one side's microphone and speaker in a test.
type room struct {
	mu    sync.Mutex
	heard []int16
	stop  chan struct{}
}

func (r *room) Close() { close(r.stop) }

func (r *room) play(fill func([]int16)) (interface{ Close() }, error) {
	r.stop = make(chan struct{})
	go func() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-r.stop:
				return
			case <-tick.C:
			}
			pcm := make([]int16, 480)
			fill(pcm)
			r.mu.Lock()
			r.heard = append(r.heard, pcm...)
			r.mu.Unlock()
		}
	}()
	return r, nil
}

// Two sides talk over a network that loses and swaps packets: each hears the
// other's pitch, and nothing of a side that is muted.
func TestTalk(t *testing.T) {
	if testing.Short() {
		t.Skip("it takes three seconds of sound")
	}
	var sides [2]*Session
	var rooms [2]room
	var mu sync.Mutex
	for i, pitch := range []float64{300, 500} {
		other := 1 - i
		s, err := Start(Config{
			play: rooms[i].play,
			listen: func(ctx context.Context, _ string, take func([]int16)) error {
				tick := time.NewTicker(10 * time.Millisecond)
				defer tick.Stop()
				for n := 0; ; n++ {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-tick.C:
					}
					pcm := make([]int16, 480)
					for k := range pcm {
						pcm[k] = int16(8000 * math.Sin(2*math.Pi*pitch*float64(n*480+k)/opus.Rate))
					}
					take(pcm)
				}
			},
			Send: func(p *rtp.Packet) error {
				if rand.IntN(20) == 0 {
					return nil
				}
				time.AfterFunc(time.Duration(rand.IntN(30))*time.Millisecond, func() {
					mu.Lock()
					s := sides[other]
					mu.Unlock()
					if s != nil {
						s.Receive(p)
					}
				})
				return nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		sides[i] = s
		mu.Unlock()
	}
	time.Sleep(2 * time.Second)
	for i, want := range []float64{500, 300} {
		rooms[i].mu.Lock()
		last := append([]int16(nil), rooms[i].heard[max(0, len(rooms[i].heard)-opus.Rate):]...)
		rooms[i].mu.Unlock()
		crossings := 0
		for k := 1; k < len(last); k++ {
			if (last[k-1] < 0) != (last[k] < 0) {
				crossings++
			}
		}
		if f := float64(crossings) / 2 * opus.Rate / float64(len(last)); math.Abs(f-want) > want/6 || level(last) < 2000 {
			t.Errorf("side %d hears %.0f Hz as loud as %.0f, not %.0f Hz", i, f, level(last), want)
		}
	}
	sides[0].SetMuted(true)
	time.Sleep(time.Second)
	rooms[1].mu.Lock()
	last := rooms[1].heard[len(rooms[1].heard)-opus.Rate/4:]
	rooms[1].mu.Unlock()
	if l := level(last); l > 100 {
		t.Errorf("a muted side is heard, as loud as %.0f", l)
	}
	for _, s := range sides {
		s.Close()
	}
}

// Without a microphone the other side is still heard, and is sent silence.
func TestTalkWithoutMicrophone(t *testing.T) {
	var r room
	sent := make(chan struct{}, 100)
	s, err := Start(Config{
		play:   r.play,
		listen: func(context.Context, string, func([]int16)) error { return errors.New("none") },
		Send:   func(*rtp.Packet) error { sent <- struct{}{}; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for range 3 {
		select {
		case <-sent:
		case <-time.After(5 * time.Second):
			t.Fatal("nothing is sent")
		}
	}
	if s.Deaf() == nil {
		t.Error("it is not told")
	}
}

// The microphone is changed in the middle of a call, also one that failed, and
// the other side is made louder and quieter.
func TestDevicesAndVolume(t *testing.T) {
	opened := make(chan string, 4)
	var fill func([]int16)
	s, err := Start(Config{
		Microphone: "broken", Send: func(*rtp.Packet) error { return nil },
		listen: func(ctx context.Context, device string, _ func([]int16)) error {
			opened <- device
			if device == "broken" {
				return errors.New("unplugged")
			}
			<-ctx.Done()
			return ctx.Err()
		},
		play: func(f func([]int16)) (interface{ Close() }, error) { fill = f; return nothing{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next := func(want string) {
		t.Helper()
		select {
		case got := <-opened:
			if got != want {
				t.Errorf("%q is opened, not %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%q is not opened", want)
		}
	}
	next("broken")
	for deadline := time.Now().Add(5 * time.Second); s.Deaf() == nil; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it is not told")
		}
	}
	s.SetMicrophone("headset")
	next("headset")
	if s.Deaf() != nil {
		t.Error("the new one is told to fail")
	}
	s.SetMicrophone("headset")
	s.SetMicrophone("")
	next("")

	heard := func(volume float64) int16 {
		s.SetVolume(volume)
		s.jitter.mu.Lock()
		s.jitter.rest = []int16{1000, -1000, 30000, -30000}
		s.jitter.mu.Unlock()
		pcm := make([]int16, 4)
		fill(pcm)
		if volume == 2 && (pcm[2] != 32767 || pcm[3] != -32768) {
			t.Errorf("too loud goes round: %v", pcm)
		}
		return pcm[0]
	}
	if a, b, c := heard(1), heard(.5), heard(2); a != 1000 || b != 500 || c != 2000 {
		t.Errorf("%d, %d and %d", a, b, c)
	}
}

type nothing struct{}

func (nothing) Close() {}

// A connection that loses a tenth of the sound is told to be weak, and one
// that got well is not.
func TestWeak(t *testing.T) {
	j := newJitter(silence{})
	seq := uint16(0)
	play := func(frames int, comes func(int) bool) {
		pcm := make([]int16, 960)
		for i := range frames {
			if comes(i) {
				j.put(seq, []byte{1})
			}
			seq++
			j.read(pcm)
		}
	}
	play(300, func(int) bool { return true })
	if j.weak() {
		t.Error("a good connection is weak")
	}
	play(400, func(i int) bool { return i%5 != 0 })
	if !j.weak() {
		t.Errorf("a loss of %.2f is not seen", j.lost)
	}
	play(400, func(int) bool { return true })
	if j.weak() {
		t.Error("it stays weak")
	}
	// The other side that stops sending is no loss.
	play(200, func(int) bool { return false })
	if j.weak() {
		t.Error("silence is a loss")
	}
}

type silence struct{}

func (silence) decode([]byte) ([]int16, error)    { return make([]int16, 960), nil }
func (silence) lost([]byte, int) ([]int16, error) { return make([]int16, 960), nil }
