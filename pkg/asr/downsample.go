// SPDX-License-Identifier: Unlicense OR MIT

package asr

import "math"

// InputRate is the rate of the sound Mono16 takes: the one voice messages are
// recorded at and every sound is played at.
const InputRate = 48000

// ratio is how many samples of the input one of the output is made of, and
// taps the length of the filter that leaves out what Rate cannot hold.
const (
	ratio = InputRate / Rate
	taps  = 16*ratio + 1
)

// lowPass is a sinc cut at 7.2 kHz, under a Hann window.
var lowPass = func() (h [taps]float32) {
	const cut = 7200.0 / InputRate
	var sum float64
	var v [taps]float64
	for i := range v {
		x := float64(i - taps/2)
		v[i] = 2 * cut
		if x != 0 {
			v[i] = math.Sin(2*math.Pi*cut*x) / (math.Pi * x)
		}
		v[i] *= .5 + .5*math.Cos(2*math.Pi*x/float64(taps+1))
		sum += v[i]
	}
	for i := range h {
		h[i] = float32(v[i] / sum)
	}
	return h
}()

// Mono16 makes sound of InputRate the recognizer's, over successive calls.
type Mono16 struct {
	// kept are the input samples the next output ones need.
	kept []float32
}

// Write returns the samples that pcm completes.
func (m *Mono16) Write(pcm []int16) []float32 {
	if m.kept == nil {
		// Silence before the first sample, for the filter to begin in.
		m.kept = make([]float32, taps/2, taps+len(pcm))
	}
	for _, v := range pcm {
		m.kept = append(m.kept, float32(v)/32768)
	}
	n := max(0, (len(m.kept)-taps)/ratio+1)
	if len(m.kept) < taps {
		n = 0
	}
	out := make([]float32, n)
	for i := range out {
		in := m.kept[i*ratio : i*ratio+taps]
		var v float32
		for k, h := range lowPass {
			v += h * in[k]
		}
		out[i] = v
	}
	m.kept = m.kept[:copy(m.kept, m.kept[n*ratio:])]
	return out
}
