// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package tgstore

import (
	"cmp"
	"image"
	"log"
	"sync"
	"sync/atomic"

	"github.com/pion/rtp"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/audio"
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
	sound  model.CallSound
	early  error

	video     *talk.Video
	own, peer atomic.Pointer[image.RGBA]
}

// openCallMedia connects a call. The sound starts once it is connected.
func openCallMedia(cfg callMediaConfig) (callMedia, error) {
	m := &callSound{muted: cfg.muted, camera: cfg.camera, sound: cfg.sound}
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
	started, sound := m.talk != nil || m.closed, m.sound
	m.mu.Unlock()
	if started {
		return
	}
	speak(sound.Speaker)
	t, err := talk.Start(talk.Config{FFmpeg: ffmpeg, Microphone: sound.Microphone, Send: m.conn.WriteAudio})
	m.mu.Lock()
	m.early = err
	closed := m.closed
	if err == nil && !closed {
		t.SetMuted(m.muted)
		apply(t, m.sound)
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

// speak has the sound go to the speaker chosen.
func speak(id string) {
	if err := audio.SetDevice(id); err != nil {
		log.Printf("call: speaker: %v", err)
	}
}

func apply(t *talk.Session, sound model.CallSound) {
	t.SetMicrophone(sound.Microphone)
	t.SetVolume(float64(cmp.Or(sound.Volume, 100)) / 100)
}

func (m *callSound) setSound(sound model.CallSound) {
	m.mu.Lock()
	other := sound.Speaker != m.sound.Speaker
	m.sound = sound
	t := m.talk
	m.mu.Unlock()
	if t == nil {
		return
	}
	apply(t, sound)
	if other {
		speak(sound.Speaker)
	}
}

func (m *callSound) weak() bool {
	m.mu.Lock()
	t := m.talk
	m.mu.Unlock()
	return t != nil && t.Weak()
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
		speak("")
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
