// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package tgstore

import (
	"image"
	"sync"
	"sync/atomic"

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
	camera bool
	early  error

	video     *talk.Video
	own, peer atomic.Pointer[image.RGBA]
}

// openCallMedia connects a call. The sound starts once it is connected.
func openCallMedia(cfg callMediaConfig) (callMedia, error) {
	m := &callSound{muted: cfg.muted, camera: cfg.camera}
	show := func(at *atomic.Pointer[image.RGBA]) func(*image.RGBA) {
		return func(im *image.RGBA) {
			at.Store(im)
			cfg.picture()
		}
	}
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
		Media: func(state tgcall.MediaState) {
			seen := state.Video == tgcall.VideoOn || state.Screen == tgcall.VideoOn
			if !seen {
				m.peer.Store(nil)
			}
			cfg.peer(state.Muted, seen)
		},
		Video:    func(p *rtp.Packet) { m.pictures(func(v *talk.Video) { v.Receive(p) }) },
		KeyFrame: func() { m.pictures((*talk.Video).KeyFrame) },
		Bitrate:  func(bits int) { m.pictures(func(v *talk.Video) { v.SetBitrate(bits) }) },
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
	m.mu.Lock()
	m.video = talk.NewVideo(talk.VideoConfig{
		FFmpeg: cfg.ffmpeg, Bitrate: tgcall.StartBitrate, Send: conn.WriteVideo, AskKeyFrame: conn.AskKeyFrame, Rotation: tgcall.Rotation,
		Picture: show(&m.peer), Own: show(&m.own), Changed: func() {
			m.mu.Lock()
			m.camera = false
			m.mu.Unlock()
			m.tell()
			cfg.cameraLost()
		},
	})
	m.mu.Unlock()
	m.tell()
	if cfg.camera {
		m.video.Camera(true)
	}
	close(ready)
	return m, nil
}

// pictures does f with the video, once it is there and until the end.
func (m *callSound) pictures(f func(*talk.Video)) {
	m.mu.Lock()
	v := m.video
	if m.closed {
		v = nil
	}
	m.mu.Unlock()
	if v != nil {
		f(v)
	}
}

// tell tells the other side of the microphone and the camera.
func (m *callSound) tell() {
	m.mu.Lock()
	state := tgcall.MediaState{Muted: m.muted}
	if m.camera {
		state.Video = tgcall.VideoOn
	}
	m.mu.Unlock()
	m.conn.SetMedia(state)
}

func (m *callSound) setCamera(on bool) {
	m.mu.Lock()
	m.camera = on
	m.mu.Unlock()
	m.tell()
	m.pictures(func(v *talk.Video) { v.Camera(on) })
}

func (m *callSound) nextCamera() { m.pictures((*talk.Video).NextCamera) }

func (m *callSound) cameras() (count int, err error) {
	m.pictures(func(v *talk.Video) { count, err = v.Cameras(), v.Err() })
	return count, err
}

func (m *callSound) shown() (own, peer *image.RGBA) { return m.own.Load(), m.peer.Load() }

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
	m.tell()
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
	t, v := m.talk, m.video
	m.talk, m.closed = nil, true
	m.mu.Unlock()
	if t != nil {
		t.Close()
	}
	if v != nil {
		v.Close()
	}
	_ = m.conn.Close()
}

func ringCall(incoming bool) (stop func()) {
	if incoming && phone.Rings {
		return func() {}
	}
	return talk.Ring(incoming)
}
