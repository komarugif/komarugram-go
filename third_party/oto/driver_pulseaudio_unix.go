// Copyright 2026 The Oto Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// Changed for KomaruGram: Suspend lets go of the system's stream
// (LOCAL_CHANGES.md).

//go:build !android && !darwin && !js && !windows && !nintendosdk && !playstation5

package oto

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/jfreymuth/pulse"

	"github.com/ebitengine/oto/v3/internal/mux"
)

type pulseContext struct {
	client  *pulse.Client
	options []pulse.PlaybackOption

	// stream is the playback stream, nil while suspended: Suspend deletes
	// it and Resume makes a new one, under ctl.
	ctl    sync.Mutex
	stream atomic.Pointer[pulse.PlaybackStream]
	// gen is the generation of the stream whose reader may take what the
	// players have: a deleted stream's reader, which may still be filling
	// a request of before, ends instead of taking it from the new one's.
	gen atomic.Int64

	mux *mux.Mux
	err atomicError
}

func newPulseContext(sampleRate int, channelCount int, mux *mux.Mux, bufferSizeInBytes int, applicationName string) (*pulseContext, error) {
	c := &pulseContext{
		mux: mux,
	}

	if applicationName == "" {
		if name, _ := os.Executable(); name != "" {
			applicationName = filepath.Base(name)
		} else {
			applicationName = "Oto"
		}
	}

	client, err := pulse.NewClient(pulse.ClientApplicationName(applicationName))
	if err != nil {
		return nil, fmt.Errorf("oto: PulseAudio client initialization failed: %w", err)
	}
	c.client = client

	options := []pulse.PlaybackOption{
		pulse.PlaybackMediaName(applicationName),
	}
	switch channelCount {
	case 1:
		options = append(options, pulse.PlaybackMono)
	case 2:
		options = append(options, pulse.PlaybackStereo)
	default:
		c.client.Close()
		return nil, fmt.Errorf("oto: PulseAudio backend supports only mono or stereo output: %d", channelCount)
	}
	options = append(options, pulse.PlaybackSampleRate(sampleRate))
	{
		latency := float64(bufferSizeInBytes) / float64(sampleRate*channelCount*4)
		if latency <= 0 {
			// If no buffer size is specified, default to a 100ms latency.
			// Without this, PulseAudio uses its own large default buffer (~2s),
			// which causes a noticeable delay before audio starts playing.
			latency = 0.1
		}
		options = append(options, pulse.PlaybackLatency(latency))
	}

	c.options = options
	if err := c.open(); err != nil {
		c.client.Close()
		return nil, err
	}

	return c, nil
}

// open makes a playback stream and starts it, which waits for the server to
// play it, about the stream's latency. c.ctl is held, or c is new.
func (c *pulseContext) open() error {
	gen := c.gen.Add(1)
	stream, err := c.client.NewPlayback(pulse.Float32Reader(func(buf []float32) (int, error) { return c.read(gen, buf) }), c.options...)
	if err != nil {
		return fmt.Errorf("oto: PulseAudio playback initialization failed: %w", err)
	}
	c.stream.Store(stream)
	stream.Start()
	return nil
}

func (c *pulseContext) read(gen int64, buf []float32) (int, error) {
	if err := c.err.Load(); err != nil {
		return 0, err
	}
	if c.gen.Load() != gen {
		return 0, pulse.EndOfData
	}

	c.mux.ReadFloat32s(buf)
	return len(buf), nil
}

// Suspend deletes the playback stream, as Telegram Desktop closes its
// device once nothing plays: the desktop sees no stream of the application
// then, and tells by that that it plays no sound (Plasma's task manager
// shows its loudspeaker while a stream of the process is not corked).
// Audio that the server has buffered is dropped.
//
// jfreymuth/pulse's PlaybackStream cannot be corked and uncorked: its
// reader drops what the server asks for while the stream is paused or
// stopped, and Resume, or an uncork asked of the server, gets a Started
// that only Start receives, which blocks the client's dispatch for good.
// Stop and Start do resume, but Start asks for a buffer of its own besides
// the one the server asks for after its flush, and after a few rounds the
// client sent the server many times what it played, which skipped through
// the sound as if played fast. A new stream starts its count afresh.
func (c *pulseContext) Suspend() error {
	c.ctl.Lock()
	defer c.ctl.Unlock()

	if err := c.Err(); err != nil {
		return err
	}
	stream := c.stream.Swap(nil)
	if stream == nil {
		return nil
	}
	c.gen.Add(1)
	stream.Close()
	return nil
}

// Resume makes a new playback stream and starts it, which waits for the
// server to play it, about the stream's latency.
func (c *pulseContext) Resume() error {
	c.ctl.Lock()
	defer c.ctl.Unlock()

	if err := c.Err(); err != nil {
		return err
	}
	if c.stream.Load() != nil {
		return nil
	}
	return c.open()
}

func (c *pulseContext) Err() error {
	if err := c.err.Load(); err != nil {
		return err
	}
	if stream := c.stream.Load(); stream != nil {
		if err := stream.Error(); err != nil {
			return fmt.Errorf("oto: PulseAudio error: %w", err)
		}
	}
	return nil
}
