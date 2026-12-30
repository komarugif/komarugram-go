// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"context"
	"fmt"
	"image"
	"strings"
	"testing"
	"time"
)

// placed are the frames the commands place, delete and let go of, by their
// places in the reel, from 1.
func placed(commands []string) string {
	var out []string
	for _, c := range commands {
		var id, p int
		if i := strings.Index(c, "a=p,i="); i >= 0 {
			fmt.Sscanf(c[i:], "a=p,i=%d", &id)
			out = append(out, fmt.Sprintf("+%d", id-firstFrame))
		} else if n, _ := fmt.Sscanf(c, "a=d,d=i,i=%d,p=%d", &id, &p); n == 2 {
			out = append(out, fmt.Sprintf("-%d", id-firstFrame))
		} else if n, _ := fmt.Sscanf(c, "a=d,d=I,i=%d", &id); n == 1 {
			out = append(out, fmt.Sprintf("x%d", id-firstFrame))
		}
	}
	return strings.Join(out, " ")
}

func newReel(t *testing.T) (*Screen, *line, *Graphic, func(n int), func(step int64) string) {
	t.Helper()
	s, out, _ := graphicsScreen(t)
	if _, err := s.OpenReel(image.Pt(2, 1)); err == nil {
		t.Error("open on a terminal that did not say it knows pictures")
	}
	answer(s)
	g, err := s.OpenReel(image.Pt(2, 1))
	if err != nil {
		t.Fatal(err)
	}
	return s, out, g, func(n int) {
			for range n {
				if err := s.AddFrame(g, image.NewRGBA(image.Rect(0, 0, 20, 15))); err != nil {
					t.Fatal(err)
				}
			}
			out.take()
		}, func(step int64) string {
			s.Step(step)
			s.Show()
			return placed(out.take())
		}
}

// The frames of a reel are pictures of their own, sent once: it shows from the
// first, waits for those on their way, and goes round once it has all.
func TestReel(t *testing.T) {
	s, out, g, add, step := newReel(t)
	draw(s, g, 0, 0, "")
	if got := placed(out.take()); got != "" || !s.Moves() {
		t.Errorf("without a frame: %q", got)
	}
	add(2)
	draw(s, g, 0, 0, "")
	if got := placed(out.take()); got != "+1" {
		t.Errorf("the first: %q", got)
	}
	for i, want := range []string{1: "+2 -1", 2: "", 3: ""} {
		if got := ""; i > 0 {
			if got = step(int64(i)); got != want {
				t.Errorf("step %d: %q, want %q", i, got, want)
			}
		}
	}
	add(1)
	s.EndReel(g)
	for i, want := range []string{"+3 -2", "+1 -3", "+2 -1"} {
		if got := step(int64(4 + i)); got != want {
			t.Errorf("step %d: %q, want %q", 4+i, got, want)
		}
	}
	s.Free(g)
	draw(s, nil, 0, 0, "")
	if got := placed(out.take()); got != "-2 x1 x2 x3" {
		t.Errorf("let go of: %q", got)
	}
	if err := s.AddFrame(g, image.NewRGBA(image.Rect(0, 0, 20, 15))); err == nil {
		t.Error("a frame is sent to one let go of")
	}
}

// One that passes has the terminal forget what was shown, and asks for more as
// it plays.
func TestReelPasses(t *testing.T) {
	s, out, g, add, step := newReel(t)
	s.PassReel(g)
	room := func() bool {
		ok, err := s.ReelRoom(context.Background(), g, 5*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for i := range reelAhead + 1 {
		if !room() {
			t.Fatalf("no room for frame %d", i)
		}
		add(1)
	}
	if room() {
		t.Error("room for all")
	}
	draw(s, g, 0, 0, "")
	out.take()
	if got := step(1); got != "+2 -1 x1" {
		t.Errorf("a step: %q", got)
	}
	if !room() {
		t.Error("no room after a step")
	}
	// Whoever waits is told that it was let go of.
	add(1)
	told := make(chan error, 1)
	go func() {
		_, err := s.ReelRoom(context.Background(), g, time.Minute)
		told <- err
	}()
	s.Free(g)
	select {
	case err := <-told:
		if err == nil {
			t.Error("room in one let go of")
		}
	case <-time.After(5 * time.Second):
		t.Error("it waits for ever")
	}
}

// A frame of the screen that found one of a reel on its way places its pictures
// before the next goes.
func TestReelGivesWay(t *testing.T) {
	s, _, g, add, _ := newReel(t)
	add(1)
	asked := make(chan bool, 1)
	s.graphics.told = func() { asked <- true }
	s.graphics.behind.Store(true)
	done := make(chan time.Duration, 1)
	go func() {
		began := time.Now()
		s.AddFrame(g, image.NewRGBA(image.Rect(0, 0, 20, 15)))
		done <- time.Since(began)
	}()
	<-asked
	s.Show()
	if took := <-done; took >= placeWait {
		t.Errorf("it waited %v", took)
	}
}

// One held stands still at its frame and asks for no more of them; it goes on
// from that frame, however long it stood.
func TestReelHolds(t *testing.T) {
	s, out, g, add, step := newReel(t)
	add(4)
	draw(s, g, 0, 0, "")
	out.take()
	step(1)
	room := func() bool {
		ok, err := s.ReelRoom(context.Background(), g, 5*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !room() {
		t.Error("no room in one that plays")
	}
	if at := s.HoldReel(g, true); at != 1 {
		t.Errorf("held at frame %d", at)
	}
	if got := step(2); got != "" || s.Moves() || room() {
		t.Errorf("held, it goes on: %q, moves %v", got, s.Moves())
	}
	told := make(chan bool, 1)
	go func() {
		ok, _ := s.ReelRoom(context.Background(), g, time.Minute)
		told <- ok
	}()
	s.HoldReel(g, false)
	select {
	case ok := <-told:
		if !ok {
			t.Error("let go on, it asks for no frames")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("whoever waits is not told")
	}
	if got := step(500); got != "+3 -2" || !s.Moves() {
		t.Errorf("it goes on by %q", got)
	}
	s.SeekReel(g, 100)
	draw(s, g, 0, 0, "")
	if got := placed(out.take()); got != "+4 -3" {
		t.Errorf("sought past its end: %q", got)
	}
}
