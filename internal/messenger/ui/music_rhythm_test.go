// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"math"
	"testing"
	"time"

	"komarugram/pkg/audio"
)

func TestMusicRhythmFollowsAudiblePosition(t *testing.T) {
	var m rhythmMeter
	var tone [rhythmHop]audio.Frame
	// Opposite stereo channels must not cancel as they would in a mono sum.
	fill := func(hz float64) {
		for i := range tone {
			x := int16(16000 * math.Sin(2*math.Pi*hz*float64(i)/audio.Rate))
			tone[i] = audio.Frame{x, -x}
		}
	}
	fill(80)
	// The pump has just decoded 10 ms at double speed, ahead of the output.
	m.analyze(tone[:200], 0, 400)
	m.analyze(tone[200:], 400, 2*rhythmHop)
	// A second of the output may have been decoded before we draw the
	// first audible kick. Newer samples must not evict it.
	var silence [rhythmHop]audio.Frame
	for i := 1; i <= 100; i++ {
		m.analyze(silence[:], int64(i*2*rhythmHop), int64((i+1)*2*rhythmHop))
	}
	if got := m.heard(19 * time.Millisecond); got != (rhythmFrame{}) {
		t.Fatal("read-ahead leaked into the UI", got)
	}
	if got := m.heard(20 * time.Millisecond); got.kick == 0 || got.spark != 0 {
		t.Fatal("expected a bass impulse", got)
	}
	if got := m.heard(21 * time.Millisecond); got.kick != 0 {
		t.Fatal("played the same kick twice", got)
	}
	m.reset()
	fill(9000)
	m.analyze(tone[:], 0, rhythmHop)
	if got := m.heard(10 * time.Millisecond); got.spark == 0 || got.kick != 0 {
		t.Fatal("expected a treble flash", got)
	}
	m.analyze(tone[:], rhythmHop, 2*rhythmHop)
	m.reset()
	if got := m.heard(20 * time.Millisecond); got != (rhythmFrame{}) {
		t.Fatal("seek retained old audio", got)
	}
}

func TestMusicRhythmSustainedNote(t *testing.T) {
	var m rhythmMeter
	var pcm [rhythmHop]audio.Frame
	for i := range pcm {
		pcm[i] = audio.Dual(int16(15000 * math.Sin(2*math.Pi*100*float64(i)/audio.Rate)))
	}
	for i := range 100 {
		m.analyze(pcm[:], int64(i*rhythmHop), int64((i+1)*rhythmHop))
	}
	if f := m.heard(time.Second); f.kick != 0 || f.spark != 0 || f.bass < 0.5 {
		t.Fatal("steady tone should sustain light without repeated attacks", f)
	}
}
