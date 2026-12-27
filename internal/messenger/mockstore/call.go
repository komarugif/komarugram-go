// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"time"

	"komarugram/internal/messenger/model"
)

var _ model.Caller = (*Store)(nil)

// demoCall is the demo's call: it rings for a while, is answered, and has no
// sound.
type demoCall struct {
	model.Call
	run int
}

// CanCall implements model.Caller.
func (s *Store) CanCall(chat int64) bool {
	c, ok := s.chatOf(chat)
	return ok && c.Kind == model.KindUser
}

// Call implements model.Caller.
func (s *Store) Call() model.Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.call.Call
}

// CallLevels implements model.Caller.
func (s *Store) CallLevels() (own, other float32) { return 0, 0 }

// setCall changes call run by f, if it is still the demo's, and what follows
// after some time by next.
func (s *Store) setCall(run int, f func(*model.Call), after time.Duration, next func()) {
	s.mu.Lock()
	if s.call.run != run {
		s.mu.Unlock()
		return
	}
	f(&s.call.Call)
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	if next != nil {
		time.AfterFunc(after, next)
	}
}

// StartCall implements model.Caller.
func (s *Store) StartCall(chat int64, _ string) {
	c, _ := s.chatOf(chat)
	s.mu.Lock()
	if s.call.Ongoing() {
		s.mu.Unlock()
		return
	}
	s.call.run++
	run := s.call.run
	s.call.Call = model.Call{State: model.CallRequesting, Peer: chat, Name: c.Title, Outgoing: true}
	s.mu.Unlock()
	state := func(to model.CallState) func(*model.Call) {
		return func(c *model.Call) {
			if c.Ongoing() {
				c.State = to
			}
		}
	}
	s.setCall(run, func(*model.Call) {}, time.Second, func() {
		s.setCall(run, state(model.CallRinging), 3*time.Second, func() {
			s.setCall(run, state(model.CallConnecting), time.Second, func() { s.demoTalk(run) })
		})
	})
}

func (s *Store) demoTalk(run int) {
	s.setCall(run, func(c *model.Call) {
		if c.Ongoing() {
			c.State, c.Since, c.Emoji = model.CallActive, time.Now(), [4]string{"🐱", "🌵", "🎸", "🍀"}
		}
	}, 0, nil)
}

// AnswerCall implements model.Caller.
func (s *Store) AnswerCall(string) {
	s.mu.Lock()
	run, incoming := s.call.run, s.call.State == model.CallIncoming
	s.mu.Unlock()
	if incoming {
		s.demoTalk(run)
	}
}

// EndCall implements model.Caller.
func (s *Store) EndCall() {
	s.mu.Lock()
	run, state := s.call.run, s.call.State
	s.mu.Unlock()
	gone := func() {
		s.setCall(run, func(c *model.Call) {
			if c.State == model.CallEnded {
				*c = model.Call{}
			}
		}, 0, nil)
	}
	switch state {
	case model.CallNone:
	case model.CallEnded:
		gone()
	default:
		s.setCall(run, func(c *model.Call) {
			if !c.Since.IsZero() {
				c.Duration = time.Since(c.Since)
			}
			c.State = model.CallEnded
		}, 3*time.Second, gone)
	}
}

// SetCallMuted implements model.Caller.
func (s *Store) SetCallMuted(muted bool) {
	s.mu.Lock()
	run := s.call.run
	s.mu.Unlock()
	s.setCall(run, func(c *model.Call) { c.Muted = muted && c.Ongoing() }, 0, nil)
}
