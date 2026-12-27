// SPDX-License-Identifier: Unlicense OR MIT

package audio

import (
	"encoding/binary"
	"io"
	"sync"
	"time"

	"github.com/ebitengine/oto/v3"
)

// liveAhead is how much of a live sound is asked for before it is heard, over
// what the output itself keeps: a playback reads a second ahead, and a call
// would lag as much.
const liveAhead = 20 * time.Millisecond

// Live is a sound made as it is played, such as the voice of a call.
type Live struct {
	player *oto.Player
	fill   func([]int16)

	mu     sync.Mutex
	closed bool
	buf    []int16
}

// PlayLive plays what fill puts out: mono samples at Rate, as many as it is
// given room for, silence where it has nothing. It is called from a goroutine
// of the output's, and no longer once Close returned.
func PlayLive(fill func([]int16)) (*Live, error) {
	ctx, err := open()
	if err != nil {
		return nil, err
	}
	l := &Live{fill: fill}
	l.player = ctx.NewPlayer(l)
	l.player.SetBufferSize(int(Rate*liveAhead/time.Second) * 4)
	hold(1)
	l.player.Play()
	return l, nil
}

// SetVoice tells the system that a call sounds, or no longer does: on Android it
// goes where calls do, on Windows to the device for calls. What else plays goes
// with it.
func SetVoice(voice bool) error {
	ctx, err := open()
	if err != nil {
		return err
	}
	return ctx.SetVoice(voice)
}

// SetDevice has all sound go to the device of the system's identifier id
// (voice.Devices), or to the system's default for "". Only Windows does it.
func SetDevice(id string) error {
	ctx, err := open()
	if err != nil {
		return err
	}
	ctx.SetDevice(id)
	return nil
}

// Read is the output's: stereo, of two bytes a sample.
func (l *Live) Read(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, io.EOF
	}
	n := len(b) / 4
	if cap(l.buf) < n {
		l.buf = make([]int16, n)
	}
	pcm := l.buf[:n]
	clear(pcm)
	l.fill(pcm)
	for i, s := range pcm {
		binary.LittleEndian.PutUint16(b[4*i:], uint16(s))
		binary.LittleEndian.PutUint16(b[4*i+2:], uint16(s))
	}
	return 4 * n, nil
}

// SetVolume sets how loud it is, 1 for as it is.
func (l *Live) SetVolume(volume float64) { l.player.SetVolume(volume) }

// Close ends the sound.
func (l *Live) Close() {
	l.mu.Lock()
	closed := l.closed
	l.closed = true
	l.mu.Unlock()
	if !closed {
		_ = l.player.Close()
		hold(-1)
	}
}
