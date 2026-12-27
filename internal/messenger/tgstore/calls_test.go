// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package tgstore

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/tgcall"
)

// telegramPrime is the group of Telegram's key exchanges.
const telegramPrime = "c71caeb9c6b1c9048e6c522f70f13f73980d40238e3e21c14934d037563d930f48198a0aa7c14058229493d22530f4dbfa336f6e0ac925139543aed44cce7c3720fd51f69458705ac68cd4fe6b6b13abdc9746512969328454f18faf8c595f642477fe96bb2a941d5bcd1d4ac8cc49880708fa9b378e3c4f3a9060bee67cf9a4a4a695811051907e162753b56b0f6b410dba74d8a84b2a14b3144e0ef1284754fd17ed950d5965b4b9dd46582db1178d169c6bc465b0d6ff9ca3928fef5b9ae4e418fc15e83ebea0f87fa9ff5eed70050ded2849f47bf959d956850ce929851f0d8115f635b105ee2e4e15d04b2454bf6f4fadf034b10403119cd8e3b92fcc5b"

// exchange is Telegram between two accounts in a test: 1 and 2.
type exchange struct {
	t      *testing.T
	stores map[int64]*Store

	mu        sync.Mutex
	hash, ga  []byte
	gb        []byte
	print     int64
	discarded []tg.PhoneCallDiscardReasonClass
	ended     bool
	// refuse is what a call is answered with, if set.
	refuse error

	gate sync.Mutex
	gone bool // the test is over, and no update is sent any more
	sent sync.WaitGroup
}

const testCallID = 77

func (x *exchange) update(to int64, u tg.UpdateClass) {
	x.gate.Lock()
	defer x.gate.Unlock()
	if x.gone {
		return
	}
	x.sent.Go(func() {
		if err := x.stores[to].Handle(context.Background(), &tg.UpdateShort{Update: u}); err != nil {
			x.t.Error(err)
		}
	})
}

func (x *exchange) call(to int64, c tg.PhoneCallClass) {
	x.update(to, &tg.UpdatePhoneCall{PhoneCall: c})
}

func (x *exchange) confirmed(public []byte) *tg.PhoneCall {
	return &tg.PhoneCall{
		ID: testCallID, AccessHash: 5, AdminID: 1, ParticipantID: 2, GAOrB: public, KeyFingerprint: x.print, P2PAllowed: true,
		Connections: []tg.PhoneConnectionClass{
			&tg.PhoneConnection{ID: 900, IP: "10.0.0.9", Port: 598, PeerTag: make([]byte, 16)},
			&tg.PhoneConnection{ID: 100, IP: "10.0.0.1", Port: 598, PeerTag: make([]byte, 16)},
			&tg.PhoneConnection{ID: 100, IP: "10.0.0.1", Port: 443, PeerTag: make([]byte, 16), TCP: true},
			&tg.PhoneConnectionWebrtc{ID: 3, IP: "10.0.0.3", Port: 1400, Stun: true},
		},
	}
}

// api answers account self's requests.
func (x *exchange) api(self int64) *tg.Client {
	other := 3 - self
	return composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		x.mu.Lock()
		defer x.mu.Unlock()
		now := int(time.Now().Unix())
		switch r := in.(type) {
		case *tg.MessagesGetDhConfigRequest:
			prime, _ := hex.DecodeString(telegramPrime)
			return &tg.MessagesDhConfig{G: 3, P: prime, Random: make([]byte, 256), Version: 1}, nil
		case *tg.PhoneRequestCallRequest:
			if x.refuse != nil {
				return nil, x.refuse
			}
			x.hash = r.GAHash
			x.call(other, &tg.PhoneCallRequested{ID: testCallID, AccessHash: 6, Date: now, AdminID: self, ParticipantID: other, GAHash: r.GAHash, Protocol: r.Protocol})
			return &tg.PhonePhoneCall{PhoneCall: &tg.PhoneCallWaiting{ID: testCallID, AccessHash: 5, Date: now, AdminID: self, ParticipantID: other}}, nil
		case *tg.PhoneReceivedCallRequest:
			x.call(other, &tg.PhoneCallWaiting{ID: testCallID, AccessHash: 5, Date: now, ReceiveDate: now})
			return &tg.BoolTrue{}, nil
		case *tg.PhoneAcceptCallRequest:
			x.gb = r.GB
			x.call(other, &tg.PhoneCallAccepted{ID: testCallID, AccessHash: 5, GB: r.GB})
			return &tg.PhonePhoneCall{PhoneCall: &tg.PhoneCallWaiting{ID: testCallID, AccessHash: 6, Date: now}}, nil
		case *tg.PhoneConfirmCallRequest:
			x.ga, x.print = r.GA, r.KeyFingerprint
			x.call(other, x.confirmed(x.ga))
			return &tg.PhonePhoneCall{PhoneCall: x.confirmed(x.gb)}, nil
		case *tg.PhoneSendSignalingDataRequest:
			x.update(other, &tg.UpdatePhoneCallSignalingData{PhoneCallID: testCallID, Data: r.Data})
			return &tg.BoolTrue{}, nil
		case *tg.PhoneDiscardCallRequest:
			x.discarded = append(x.discarded, r.Reason)
			if !x.ended {
				x.ended = true
				gone := &tg.PhoneCallDiscarded{ID: testCallID, Duration: r.Duration}
				gone.SetReason(r.Reason)
				x.call(other, gone)
			}
			return &tg.Updates{}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
}

// line is the media of a call in a test.
type line struct {
	cfg callMediaConfig

	mu     sync.Mutex
	got    []string
	muted  bool
	camera bool
	sound  model.CallSound
	closed bool
}

func (l *line) receive(p []byte)               { l.mu.Lock(); l.got = append(l.got, string(p)); l.mu.Unlock() }
func (l *line) setMuted(m bool)                { l.mu.Lock(); l.muted = m; l.mu.Unlock() }
func (l *line) levels() (own, other float32)   { return .1, .2 }
func (l *line) setCamera(on bool)              { l.mu.Lock(); l.camera = on; l.mu.Unlock() }
func (l *line) nextCamera()                    {}
func (l *line) cameras() (int, error)          { return 1, nil }
func (l *line) shown() (own, peer *image.RGBA) { return nil, nil }
func (l *line) setSound(s model.CallSound)     { l.mu.Lock(); l.sound = s; l.mu.Unlock() }
func (l *line) weak() bool                     { return false }
func (l *line) problem() error                 { return nil }
func (l *line) close()                         { l.mu.Lock(); l.closed = true; l.mu.Unlock() }
func (l *line) state() (closed, muted bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed, l.muted
}
func (l *line) heard() (packets []string) { l.mu.Lock(); defer l.mu.Unlock(); return l.got }
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
	}
}

// twoAccounts are two accounts who know each other. lines gets their media.
func twoAccounts(t *testing.T) (x *exchange, a, b *Store, lines chan *line) {
	x = &exchange{t: t, stores: map[int64]*Store{}}
	lines = make(chan *line, 2)
	for self := int64(1); self <= 2; self++ {
		s := testStore(t)
		s.rememberPeers([]tg.UserClass{
			&tg.User{ID: 3 - self, AccessHash: 9, FirstName: "Other"}, &tg.User{ID: self, AccessHash: 9, FirstName: "Me", Self: true},
			&tg.User{ID: 6, AccessHash: 9, FirstName: "Bot", Bot: true}, &tg.User{ID: serviceUser, AccessHash: 9, FirstName: "Telegram"},
		}, nil)
		s.history.api = x.api(self)
		s.call.open = func(cfg callMediaConfig) (callMedia, error) {
			l := &line{cfg: cfg}
			lines <- l
			return l, nil
		}
		x.stores[self] = s
	}
	t.Cleanup(func() {
		x.stores[1].EndCall()
		x.stores[2].EndCall()
		x.gate.Lock()
		x.gone = true
		x.gate.Unlock()
		x.sent.Wait()
	})
	return x, x.stores[1], x.stores[2], lines
}

func in(s *Store, state model.CallState) func() bool {
	return func() bool { return s.Call().State == state }
}

func TestCall(t *testing.T) {
	x, a, b, lines := twoAccounts(t)
	if a.CanCall(1) || a.CanCall(6) || a.CanCall(serviceUser) || a.CanCall(12345) || !a.CanCall(2) {
		t.Error("who can be called is wrong")
	}
	a.StartCall(2, false, "")
	until(t, "the caller hears it ring", in(a, model.CallRinging))
	if c := b.Call(); c.State != model.CallIncoming || c.Peer != 1 || c.Outgoing {
		t.Fatalf("the other side has %+v", c)
	}
	a.SetCallMuted(true)
	b.AnswerCall(false, "")
	first, second := <-lines, <-lines
	if string(first.cfg.key) != string(second.cfg.key) || first.cfg.outgoing == second.cfg.outgoing || !first.cfg.direct {
		t.Fatal("the two sides do not match")
	}
	caller, callee := first, second
	if !caller.cfg.outgoing {
		caller, callee = second, first
	}
	if !caller.cfg.muted {
		t.Error("the caller is not muted")
	}
	if s := caller.cfg.servers; len(s) != 3 || s[0].ID != 2 || s[1].ID != 1 || s[2].ID != 0 || !s[2].STUN {
		t.Errorf("servers %+v", s)
	}
	caller.cfg.signal([]byte("setup"))
	until(t, "the signaling comes", func() bool { return len(callee.heard()) == 1 })
	caller.cfg.state(tgcall.Connected)
	callee.cfg.state(tgcall.Connected)
	callee.cfg.peer(true, false)
	ca, cb := a.Call(), b.Call()
	if ca.State != model.CallActive || cb.State != model.CallActive || ca.Since.IsZero() || ca.Emoji != cb.Emoji || ca.Emoji[0] == "" || !cb.PeerMuted {
		t.Errorf("%+v\n%+v", ca, cb)
	}
	callee.cfg.state(tgcall.Lost)
	if b.Call().State != model.CallLost {
		t.Error("a lost connection is not told")
	}
	callee.cfg.state(tgcall.Connected)
	b.EndCall()
	until(t, "the other side is told", in(a, model.CallEnded))
	if c := a.Call(); c.End != model.CallHungUp || c.Err != nil {
		t.Errorf("ended as %+v", c)
	}
	until(t, "the media is closed", func() bool {
		x, _ := caller.state()
		y, _ := callee.state()
		return x && y
	})
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(x.discarded) != 1 {
		t.Errorf("discarded %d times", len(x.discarded))
	}
}

func TestCallTurnedDown(t *testing.T) {
	x, a, b, _ := twoAccounts(t)
	a.StartCall(2, false, "")
	until(t, "it rings", in(a, model.CallRinging))
	b.EndCall()
	until(t, "the caller is told", in(a, model.CallEnded))
	if c := a.Call(); c.End != model.CallBusy {
		t.Errorf("%+v", c)
	}
	x.mu.Lock()
	if _, ok := x.discarded[0].(*tg.PhoneCallDiscardReasonBusy); !ok {
		t.Errorf("discarded with %T", x.discarded[0])
	}
	x.mu.Unlock()
	a.EndCall()
	if a.Call().State != model.CallNone {
		t.Error("the call that ended is not let go of")
	}
}

func TestCallNotAnswered(t *testing.T) {
	defer func(d time.Duration) { callRingTimeout = d }(callRingTimeout)
	callRingTimeout = 300 * time.Millisecond
	_, a, b, _ := twoAccounts(t)
	a.StartCall(2, false, "")
	until(t, "it ends", in(a, model.CallEnded))
	until(t, "it stops ringing", in(b, model.CallEnded))
	if c := a.Call(); c.End != model.CallNoAnswer {
		t.Errorf("%+v", c)
	}
}

func TestCallRefusedByPrivacy(t *testing.T) {
	x, a, _, _ := twoAccounts(t)
	x.refuse = tgerr.New(403, "USER_PRIVACY_RESTRICTED")
	a.StartCall(2, false, "")
	until(t, "it ends", in(a, model.CallEnded))
	if c := a.Call(); c.End != model.CallFailed || !errors.Is(c.Err, model.ErrCallPrivacy) {
		t.Errorf("%+v", c)
	}
}

// Someone who calls during a call is told the account is busy, and an old
// update of a call rings nothing.
func TestCallWhileBusy(t *testing.T) {
	x, a, b, _ := twoAccounts(t)
	old := &tg.PhoneCallRequested{ID: 5, Date: int(time.Now().Add(-time.Hour).Unix()), AdminID: 1, GAHash: make([]byte, 32)}
	_ = b.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdatePhoneCall{PhoneCall: old}})
	if b.Call().State != model.CallNone {
		t.Fatal("a call of an hour ago rings")
	}
	a.StartCall(2, false, "")
	until(t, "it rings", in(a, model.CallRinging))
	x.mu.Lock()
	x.ended = true // the fake knows one call; the discard is of the second
	x.mu.Unlock()
	_ = b.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdatePhoneCall{PhoneCall: &tg.PhoneCallRequested{ID: 6, Date: int(time.Now().Unix()), AdminID: 3, GAHash: make([]byte, 32)}}})
	until(t, "the second caller is told", func() bool { x.mu.Lock(); defer x.mu.Unlock(); return len(x.discarded) == 1 })
	if c := b.Call(); c.State != model.CallIncoming || c.Peer != 1 {
		t.Errorf("the first call is %+v", c)
	}
}

// A caller that shows another public value than it promised could have chosen
// it for the emoji to match.
func TestCallerWhoCheatsIsRefused(t *testing.T) {
	x, a, b, lines := twoAccounts(t)
	a.StartCall(2, false, "")
	until(t, "it rings", in(a, model.CallRinging))
	b.call.mu.Lock()
	b.call.commitment = make([]byte, 32)
	b.call.mu.Unlock()
	b.AnswerCall(false, "")
	until(t, "it ends", in(b, model.CallEnded))
	if c := b.Call(); c.End != model.CallFailed {
		t.Errorf("%+v", c)
	}
	_ = x
	if l := <-lines; !l.cfg.outgoing {
		t.Error("the callee connected")
	}
}

// The whole way, with real connections between the two, over the machine's
// own network; the sound is left out.
func TestCallConnects(t *testing.T) {
	if testing.Short() {
		t.Skip("it opens sockets")
	}
	_, a, b, _ := twoAccounts(t)
	for _, s := range []*Store{a, b} {
		s.call.open = func(cfg callMediaConfig) (callMedia, error) {
			m := &callSound{closed: true} // no sound starts
			conn, err := tgcall.Dial(tgcall.Config{
				Key: cfg.key, Outgoing: cfg.outgoing, Direct: true, Signal: cfg.signal, State: cfg.state,
				Media: func(s tgcall.MediaState) { cfg.peer(s.Muted, s.Video == tgcall.VideoOn) },
			})
			m.conn = conn
			return m, err
		}
	}
	a.StartCall(2, false, "")
	until(t, "it rings", in(a, model.CallRinging))
	b.AnswerCall(false, "")
	until(t, "the caller is connected", in(a, model.CallActive))
	until(t, "the callee is connected", in(b, model.CallActive))
	a.SetCallMuted(true)
	until(t, "the mute is told", func() bool { return b.Call().PeerMuted })
	// The camera of a test is none: only the word of it goes on its way.
	b.SetCallCamera(true)
	until(t, "the camera is told", func() bool { return a.Call().PeerCamera && b.Call().Camera })
	b.SetCallCamera(false)
	until(t, "it is told to be off", func() bool { return !a.Call().PeerCamera })
	a.EndCall()
	until(t, "it ends", in(b, model.CallEnded))
}
