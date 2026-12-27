// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"log"
	"sync"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/phone"
)

// phoneCalls tells the system of the calls of the accounts, for a phone to
// ring and show them where the client's window does not (pkg/phone).
type phoneCalls struct {
	mu sync.Mutex
	// of is the account the system knows a call of, nil for none.
	of *accountSession
}

// changed follows a change of the account's store.
func (p *phoneCalls) changed(h *accountWindows, s *accountSession) {
	if !phone.Rings || s.store == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	c := s.store.Call()
	if !c.Ongoing() {
		if p.of == s {
			p.of = nil
			phone.OnAction(nil)
			tellPhone(nil)
		}
		return
	}
	if p.of != nil && p.of != s {
		return
	}
	g := h.preferences.Global()
	if p.of == nil {
		p.of = s
		phone.OnAction(func(a phone.Action) {
			if a == phone.Answer {
				s.store.AnswerCall(false, h.preferences.Global().FFmpegPath)
				return
			}
			s.store.EndCall()
		})
	}
	tellPhone(phoneCall(c, localization.For(g.Language), g.Notify.Name && !s.locked.Load()))
}

func tellPhone(c *phone.Call) {
	if err := phone.Show(c); err != nil {
		log.Printf("call: tell the system: %v", err)
	}
}

// phoneCall is the call c for the system, with the person's name if named is
// set.
func phoneCall(c model.Call, l localization.Catalog, named bool) *phone.Call {
	out := &phone.Call{
		State: phone.Calling, Name: c.Name, Status: l.T("call.ongoing"),
		Answer: l.T("call.answer"), Decline: l.T("call.decline"), End: l.T("call.end"), Kind: l.T("call.kind"),
	}
	if !named || out.Name == "" {
		out.Name = l.T("app.title")
	}
	switch c.State {
	case model.CallIncoming:
		out.State, out.Status = phone.Incoming, l.T("call.rings")
	case model.CallRequesting, model.CallRinging:
		out.Status = l.T("call.ringing")
	case model.CallConnecting:
		out.Status = l.T("call.connecting")
	case model.CallActive, model.CallLost:
		out.State = phone.Talking
	}
	return out
}
