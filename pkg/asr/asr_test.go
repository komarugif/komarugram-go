// SPDX-License-Identifier: Unlicense OR MIT

package asr

import (
	"math"
	"testing"
)

func TestText(t *testing.T) {
	words := []Word{{Text: "Привет,", Start: 1}, {Text: "мир"}, {Text: ".", Join: true}, {Text: "\n\n", Join: true}, {Text: "Дальше", Start: 2}}
	var at []int
	got := Text(words, func(w Word, offset int) { at = append(at, offset) })
	if want := "Привет, мир.\n\nДальше"; got != want {
		t.Fatalf("%q", got)
	}
	if last := at[len(at)-1]; len(at) != 4 || got[last:] != "Дальше" {
		t.Errorf("words at %v", at)
	}
}

// tone is the strength of a tone of hz in what comes of it at Rate.
func tone(hz float64, pieces int) float64 {
	pcm := make([]int16, InputRate)
	for i := range pcm {
		pcm[i] = int16(16384 * math.Sin(2*math.Pi*hz*float64(i)/InputRate))
	}
	var m Mono16
	var out []float32
	for len(pcm) > 0 {
		n := min(len(pcm), pieces)
		out = append(out, m.Write(pcm[:n])...)
		pcm = pcm[n:]
	}
	var sum float64
	for _, v := range out[100 : len(out)-100] {
		sum += float64(v) * float64(v)
	}
	return math.Sqrt(2*sum/float64(len(out)-200)) * 2
}

// Speech stays as it is, what the lower rate cannot hold is left out rather than
// heard as something else, and the sizes of the pieces do not matter.
func TestMono16(t *testing.T) {
	for _, hz := range []float64{200, 1000, 5000} {
		if got := tone(hz, 4800); math.Abs(got-1) > .02 {
			t.Errorf("%v Hz came at %.3f", hz, got)
		}
	}
	for _, hz := range []float64{10000, 15000, 20000} {
		if got := tone(hz, 4800); got > .01 {
			t.Errorf("%v Hz came at %.3f", hz, got)
		}
	}
	if a, b := tone(1000, 48000), tone(1000, 7); math.Abs(a-b) > 1e-4 {
		t.Errorf("in pieces: %v and %v", a, b)
	}
}
