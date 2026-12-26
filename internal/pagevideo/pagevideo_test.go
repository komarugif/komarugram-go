// SPDX-License-Identifier: Unlicense OR MIT

package pagevideo

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
)

// fakeVideo is an element that has a picture as soon as it is in the page.
type fakeVideo struct {
	playing, shown, hidden, closed bool
	at                             placing
	time                           time.Duration
}

func (v *fakeVideo) Resume()                   { v.playing = true }
func (v *fakeVideo) Pause()                    { v.playing = false }
func (v *fakeVideo) Time() time.Duration       { return v.time }
func (v *fakeVideo) SeekTime(at time.Duration) { v.time = at }
func (v *fakeVideo) Ready() bool               { return v.shown }
func (v *fakeVideo) Still(image.Point) image.Image {
	return image.NewUniform(image.Black)
}
func (v *fakeVideo) show(_ *Host, at placing) { v.at, v.shown, v.hidden = at, true, false }
func (v *fakeVideo) hide()                    { v.hidden = true }
func (v *fakeVideo) Close()                   { v.closed = true }

// harness is a window and a clip in it, on a clock of the test's.
type harness struct {
	t      *testing.T
	host   *Host
	clip   *Clip
	made   []*fakeVideo
	stills int
	clock  time.Time
	timers []timer
}

type timer struct {
	at time.Time
	do func()
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, host: NewHost(), clock: time.Unix(1, 0)}
	h.clip = &Clip{size: image.Pt(640, 480), changed: func() {}, kept: func(image.Image) { h.stills++ }}
	h.clip.make = func(at time.Duration) element {
		v := &fakeVideo{time: at}
		h.made = append(h.made, v)
		return v
	}
	oldNow, oldAfter := now, after
	now = func() time.Time { return h.clock }
	after = func(d time.Duration, do func()) { h.timers = append(h.timers, timer{h.clock.Add(d), do}) }
	t.Cleanup(func() { now, after = oldNow, oldAfter })
	return h
}

func (h *harness) wait(d time.Duration) {
	h.clock = h.clock.Add(d)
	due := h.timers
	h.timers = nil
	for _, t := range due {
		if t.at.After(h.clock) {
			h.timers = append(h.timers, t)
		} else {
			t.do()
		}
	}
}

// frame draws the clip at each of places, and tells where the window is open.
func (h *harness) frame(play bool, places ...image.Point) []bool {
	h.t.Helper()
	h.host.Begin()
	var open []bool
	for _, p := range places {
		rect := image.Rectangle{Min: p, Max: p.Add(image.Pt(100, 100))}
		o := &opening{Hole: h.clip.Hole(play), host: h.host}
		open = append(open, o.OpenHole(f32.Pt(float32(rect.Min.X), float32(rect.Min.Y)), f32.Pt(float32(rect.Max.X), float32(rect.Max.Y)), rect))
	}
	h.host.End()
	return open
}

// settled plays the clip at places, for them to have stood long enough.
func (h *harness) settled(places ...image.Point) {
	h.t.Helper()
	h.frame(true, places...)
	h.wait(settle)
	for i, open := range h.frame(true, places...) {
		if !open {
			h.t.Fatalf("place %d does not show the video once it stands", i)
		}
	}
}

// A list that scrolls shows stills, its videos paused, and they play on in the
// new place once it stands.
func TestVideoStandsStillWhileItsPlaceMoves(t *testing.T) {
	h := newHarness(t)
	h.settled(image.Pt(0, 0))
	v := h.made[0]
	if !v.playing {
		t.Fatal("it does not play where it stands")
	}
	// The frame that moves it first has no still of the moment yet.
	if !h.frame(true, image.Pt(0, 10))[0] || v.at.rect.Min.Y != 10 {
		t.Error("the video does not go with its place until there is a still")
	}
	if v.playing || h.stills != 1 {
		t.Errorf("moving: playing %v, stills %d", v.playing, h.stills)
	}
	for y := 20; y < 100; y += 10 {
		h.wait(50 * time.Millisecond)
		if h.frame(true, image.Pt(0, y))[0] || v.playing {
			t.Fatalf("at %d the video shows while it moves", y)
		}
	}
	h.wait(settle)
	if !h.frame(true, image.Pt(0, 90))[0] || !v.playing || v.at.rect.Min.Y != 90 {
		t.Error("it does not play on where it came to stand")
	}
	if len(h.made) != 1 {
		t.Errorf("%d videos made for one place", len(h.made))
	}
}

// The same GIF in two places plays in both, and one that moves does not stop
// the other.
func TestVideoInTwoPlaces(t *testing.T) {
	h := newHarness(t)
	h.settled(image.Pt(0, 0), image.Pt(0, 300))
	if len(h.made) != 2 {
		t.Fatalf("%d videos for two places", len(h.made))
	}
	h.wait(time.Second)
	h.frame(true, image.Pt(0, 0), image.Pt(0, 310))
	if open := h.frame(true, image.Pt(0, 0), image.Pt(0, 320)); !open[0] || open[1] {
		t.Errorf("open %v, want the one that stands alone", open)
	}
}

// Paused, or under a shade, it gives its place to a still of the moment.
func TestPausedVideoLeavesItsStill(t *testing.T) {
	h := newHarness(t)
	h.settled(image.Pt(0, 0))
	if !h.frame(false, image.Pt(0, 0))[0] || h.stills != 1 || h.made[0].playing {
		t.Fatal("no still was taken as it paused")
	}
	if h.frame(false, image.Pt(0, 0))[0] {
		t.Error("the video shows, not its still")
	}
	if !h.frame(true, image.Pt(0, 0))[0] || !h.made[0].playing {
		t.Error("it does not play on at once where it stood")
	}
}

// Out of sight a video stops, and is given back after a while, unless it came
// back.
func TestVideoOutOfSightIsGivenBack(t *testing.T) {
	h := newHarness(t)
	h.settled(image.Pt(0, 0))
	h.frame(true)
	if v := h.made[0]; v.playing || !v.hidden || v.closed {
		t.Fatalf("out of sight: %+v", v)
	}
	h.wait(linger / 2)
	h.settled(image.Pt(0, 0))
	h.wait(linger)
	if h.made[0].closed {
		t.Fatal("closed in sight")
	}
	h.frame(true)
	h.wait(linger)
	if !h.made[0].closed || len(h.host.views) != 0 || len(h.clip.views) != 0 {
		t.Error("the video is kept out of sight")
	}
}

// A video with a sound is its owner's to pause: scrolled, it shows a still and
// is heard on. It shows in another place, the player that floats, once it left
// the first.
func TestVideoWithSoundPlaysOnUnseen(t *testing.T) {
	h := newHarness(t)
	v := &fakeVideo{playing: true}
	h.clip.own = v
	h.settled(image.Pt(0, 0))
	h.frame(true, image.Pt(0, 10))
	h.frame(true, image.Pt(0, 20))
	h.frame(true)
	if !v.playing || h.stills == 0 {
		t.Fatalf("scrolled away: playing %v, stills %d", v.playing, h.stills)
	}
	h.settled(image.Pt(400, 0))
	if v.at.rect.Min.X != 400 || len(h.clip.views) != 1 {
		t.Errorf("it shows at %v, in %d places", v.at.rect, len(h.clip.views))
	}
	// Its window closed, it can show in another.
	h.host.Close()
	h.host = NewHost()
	h.settled(image.Pt(50, 50))
	h.clip.Close()
	if v.closed {
		t.Error("closed by its clip, not by its owner")
	}
}
