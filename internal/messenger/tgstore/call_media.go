// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package tgstore

import (
	"sync"

	"github.com/pion/rtp"

	"komarugram/pkg/phone"
	"komarugram/pkg/talk"
	"komarugram/pkg/tgcall"
)

// callsSupported: a browser has WebRTC of its own, which is not used yet.
const callsSupported = true

// callSound is the connection of a call and its sound.
type callSound struct {
	conn *tgcall.Conn

	mu     sync.Mutex
	talk   *talk.Session
	closed bool
	muted  bool
	early  error
}

// openCallMedia connects a call. The sound starts once it is connected.
func openCallMedia(cfg callMediaConfig) (callMedia, error) {
	m := &callSound{muted: cfg.muted}
	ready := make(chan struct{})
	conn, err := tgcall.Dial(tgcall.Config{
		Key: cfg.key, Outgoing: cfg.outgoing, Direct: cfg.direct, Servers: cfg.servers,
		Signal: cfg.signal,
		State: func(s tgcall.State) {
			<-ready
			if s == tgcall.Connected {
				m.start(cfg.ffmpeg)
			}
			cfg.state(s)
		},
		Media: func(state tgcall.MediaState) { cfg.peerMuted(state.Muted) },
		Audio: func(p *rtp.Packet) {
			m.mu.Lock()
			t := m.talk
			m.mu.Unlock()
			if t != nil {
				t.Receive(p)
			}
		},
	})
	if err != nil {
		close(ready)
		return nil, err
	}
	m.conn = conn
	conn.SetMedia(tgcall.MediaState{Muted: cfg.muted})
	close(ready)
	return m, nil
}

// start starts the sound, once. It is called from one goroutine, and takes a
// while, over which the lock is not held: the window asks for the levels.
func (m *callSound) start(ffmpeg string) {
	m.mu.Lock()
	started := m.talk != nil || m.closed
	m.mu.Unlock()
	if started {
		return
	}
	t, err := talk.Start(talk.Config{FFmpeg: ffmpeg, Send: m.conn.WriteAudio})
	m.mu.Lock()
	m.early = err
	closed := m.closed
	if err == nil && !closed {
		t.SetMuted(m.muted)
		m.talk = t
	}
	m.mu.Unlock()
	if err == nil && closed {
		t.Close()
	}
}

func (m *callSound) receive(packet []byte) { _ = m.conn.Receive(packet) }

func (m *callSound) setMuted(muted bool) {
	m.mu.Lock()
	m.muted = muted
	if m.talk != nil {
		m.talk.SetMuted(muted)
	}
	m.mu.Unlock()
	m.conn.SetMedia(tgcall.MediaState{Muted: muted})
}

func (m *callSound) levels() (own, other float32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.talk == nil {
		return 0, 0
	}
	return m.talk.Levels()
}

func (m *callSound) problem() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.talk == nil {
		return m.early
	}
	return m.talk.Deaf()
}

func (m *callSound) close() {
	m.mu.Lock()
	t := m.talk
	m.talk, m.closed = nil, true
	m.mu.Unlock()
	if t != nil {
		t.Close()
	}
	_ = m.conn.Close()
}

func ringCall(incoming bool) (stop func()) {
	if incoming && phone.Rings {
		return func() {}
	}
	return talk.Ring(incoming)
}
