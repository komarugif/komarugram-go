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

	"github.com/jfreymuth/pulse"

	"github.com/ebitengine/oto/v3/internal/mux"
)

type pulseContext struct {
	client  *pulse.Client
	options []pulse.PlaybackOption
	mux     *mux.Mux

	// ctl serializes Suspend and Resume. The reader only takes mu, since
	// Start waits for the reader and Close may need it to finish a request.
	ctl    sync.Mutex
	mu     sync.Mutex
	stream *pulse.PlaybackStream // guarded by mu, nil while suspended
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
	if err := c.Resume(); err != nil {
		c.client.Close()
		return nil, err
	}

	return c, nil
}

func (c *pulseContext) read(stream *pulse.PlaybackStream, buf []float32) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Do not let a late request from a previous stream consume new audio.
	if c.stream != stream {
		return 0, pulse.EndOfData
	}
	c.mux.ReadFloat32s(buf)
	return len(buf), nil
}

// Suspend removes the sink input so the desktop sees the session as idle.
// This discards any audio still queued on the server.
func (c *pulseContext) Suspend() error {
	c.ctl.Lock()
	defer c.ctl.Unlock()

	if err := c.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	stream := c.stream
	c.stream = nil
	c.mu.Unlock()
	if stream != nil {
		stream.Close()
	}
	return nil
}

// Resume creates a fresh stream. In jfreymuth/pulse v0.1.3, a paused
// stream can lose requests, and restarting it with Stop and Start can
// cause the reader to consume audio faster than the server plays it.
func (c *pulseContext) Resume() error {
	c.ctl.Lock()
	defer c.ctl.Unlock()

	c.mu.Lock()
	active := c.stream != nil
	c.mu.Unlock()
	if active {
		return c.Err()
	}

	var stream *pulse.PlaybackStream
	reader := pulse.Float32Reader(func(buf []float32) (int, error) {
		return c.read(stream, buf)
	})
	stream, err := c.client.NewPlayback(reader, c.options...)
	if err != nil {
		return fmt.Errorf("oto: PulseAudio playback initialization failed: %w", err)
	}
	c.mu.Lock()
	c.stream = stream
	c.mu.Unlock()
	stream.Start()
	return c.Err()
}

func (c *pulseContext) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Only the server can close a stream still attached to the context.
	// PlaybackStream.Error is not synchronized with Start. The client tells
	// of the lost connection while no stream is attached too, between a
	// Suspend and a Resume.
	if c.client.Closed() || c.stream != nil && c.stream.Closed() {
		return fmt.Errorf("oto: PulseAudio error: %w", pulse.ErrConnectionClosed)
	}
	return nil
}
