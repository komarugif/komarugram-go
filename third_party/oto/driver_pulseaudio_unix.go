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
	client *pulse.Client
	stream *pulse.PlaybackStream

	// ctl serializes Suspend and Resume, which cork and uncork the stream.
	ctl sync.Mutex
	// suspended is set while the stream is corked: read puts out silence
	// then, and takes nothing of the players.
	suspended atomic.Bool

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

	stream, err := c.client.NewPlayback(pulse.Float32Reader(c.read), options...)
	if err != nil {
		c.client.Close()
		return nil, fmt.Errorf("oto: PulseAudio playback initialization failed: %w", err)
	}
	c.stream = stream
	c.stream.Start()

	return c, nil
}

func (c *pulseContext) read(buf []float32) (int, error) {
	if err := c.err.Load(); err != nil {
		return 0, err
	}
	// The stream is corked while suspended, and the server asks for nothing;
	// what it asked for before the cork is silence, dropped when the stream
	// is started again. Waiting here instead would block the client's
	// dispatch of replies on this stream's next request, and the cork itself.
	if c.suspended.Load() {
		clear(buf)
		return len(buf), nil
	}

	c.mux.ReadFloat32s(buf)
	return len(buf), nil
}

// Suspend corks the stream: the server plays nothing and asks for nothing,
// and the stream shows as corked to the desktop, which tells by that
// whether the application is playing sound (as Plasma's task manager does).
// Audio that the server has already buffered is dropped by Resume.
func (c *pulseContext) Suspend() error {
	c.ctl.Lock()
	defer c.ctl.Unlock()

	if err := c.Err(); err != nil {
		return err
	}
	if c.suspended.Swap(true) {
		return nil
	}
	c.stream.Pause()
	return nil
}

// Resume starts the corked stream again from an empty buffer: Stop and
// Start flush what the server held from before Suspend, then uncork the
// stream once it is filled with what the players have now. Start waits for
// the server to begin playing, about the stream's latency.
func (c *pulseContext) Resume() error {
	c.ctl.Lock()
	defer c.ctl.Unlock()

	if err := c.Err(); err != nil {
		return err
	}
	if !c.suspended.Swap(false) {
		return nil
	}
	c.stream.Stop()
	c.stream.Start()
	return nil
}

func (c *pulseContext) Err() error {
	if err := c.err.Load(); err != nil {
		return err
	}
	if err := c.stream.Error(); err != nil {
		return fmt.Errorf("oto: PulseAudio error: %w", err)
	}
	return nil
}
