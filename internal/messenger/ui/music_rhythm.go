// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"math"
	"sync"
	"time"

	"komarugram/pkg/audio"
)

// The audio pump can be hundreds of milliseconds ahead of playback. Keep
// only measurements, timestamped in source time (also at non-unit tempo).
// The pump owns the filters. The window consumes the ring without ever
// taking audioSource.mu, which can be held across a slow decoder read.
type rhythmMeter struct {
	analysis rhythmAnalysis
	mu       sync.Mutex
	// Include the device queue as well as the decoder pump. On Windows
	// the reader can be more than 850 ms ahead of Playback.Position.
	ring        [256]rhythmFrame
	head, count int
	current     rhythmFrame
}

type rhythmFrame struct {
	at              time.Duration
	bass, mid, high float32
	kick, spark     float32
}

type rhythmAnalysis struct {
	channels        [2]rhythmFilter
	power           [3]float32
	samples         int
	bass, mid, high rhythmBand
}

// Three inexpensive crossovers at 48 kHz. Cascading two stages on the
// bass and treble paths keeps vocals from firing both kinds of accent.
type rhythmFilter struct {
	low, bass, body, air, high float32
}

func (f *rhythmFilter) add(x float32, power *[3]float32) {
	// Low-pass coefficients are 1-exp(-2*pi*frequency/audio.Rate).
	f.low += 0.01944 * (x - f.low) // 150 Hz
	f.bass += 0.01944 * (f.low - f.bass)
	f.body += 0.23033 * (x - f.body) // 2 kHz
	f.air += 0.48030 * (x - f.air)   // 5 kHz
	treble := x - f.air
	f.high += 0.48030 * (treble - f.high)
	mid, high := f.body-f.low, treble-f.high
	power[0] += f.bass * f.bass
	power[1] += mid * mid
	power[2] += high * high
}

type rhythmBand struct {
	peak, average float32
	cooldown      int
}

// Compare each band's short-term energy with its recent average. A
// sustained note keeps the glow alive without firing a kick every frame.
func (b *rhythmBand) measure(power, floor float32, hold int) (level, attack float32) {
	rms := float32(math.Sqrt(float64(power)/(2*rhythmHop))) / 32768
	b.peak = max(floor, rms, b.peak*0.996)
	level = min(1, rms/b.peak)
	if b.cooldown > 0 {
		b.cooldown--
	} else if rise := (rms - 1.42*b.average) / b.peak; rise > 0.14 && rms > floor*0.18 {
		attack = min(1, rise*1.6)
		b.cooldown = hold
	}
	b.average += 0.11 * (rms - b.average)
	return
}

const rhythmHop = audio.Rate / 100

func (m *rhythmMeter) analyze(pcm []audio.Frame, from, to int64) {
	a := &m.analysis
	for i, sample := range pcm {
		// Measure channel powers independently, including out-of-phase stereo.
		a.channels[0].add(float32(sample[0]), &a.power)
		a.channels[1].add(float32(sample[1]), &a.power)
		a.samples++
		if a.samples != rhythmHop {
			continue
		}
		pos := from + (to-from)*int64(i+1)/int64(len(pcm))
		f := rhythmFrame{at: time.Duration(pos) * time.Second / audio.Rate}
		f.bass, f.kick = a.bass.measure(a.power[0], 0.035, 15)
		f.mid, _ = a.mid.measure(a.power[1], 0.025, 0)
		f.high, f.spark = a.high.measure(a.power[2], 0.006, 6)
		a.samples = 0
		a.power = [3]float32{}
		m.publish(f)
	}
}

func (m *rhythmMeter) publish(f rhythmFrame) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.count == len(m.ring) {
		m.head = (m.head + 1) % len(m.ring)
		m.count--
	}
	m.ring[(m.head+m.count)%len(m.ring)] = f
	m.count++
}

// An accent lasts only one read, even when two UI frames share the same
// position. Do not lose brief transients between redraws.
func (m *rhythmMeter) heard(at time.Duration) rhythmFrame {
	m.mu.Lock()
	defer m.mu.Unlock()
	var kick, spark float32
	for m.count > 0 && m.ring[m.head].at <= at {
		f := m.ring[m.head]
		m.head = (m.head + 1) % len(m.ring)
		m.count--
		if at-f.at < 100*time.Millisecond {
			kick = max(kick, f.kick)
			spark = max(spark, f.spark)
		}
		m.current = f
	}
	f := m.current
	if at < f.at || at-f.at > 100*time.Millisecond {
		return rhythmFrame{}
	}
	f.kick, f.spark = kick, spark
	return f
}

// Called by the pump between reads, never by the window.
func (m *rhythmMeter) reset() {
	m.analysis = rhythmAnalysis{}
	m.mu.Lock()
	m.head, m.count = 0, 0
	m.current = rhythmFrame{}
	m.mu.Unlock()
}
