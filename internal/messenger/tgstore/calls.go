// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"image"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/phone"
	"komarugram/pkg/tgcall"
)

// The times a call may take, as Telegram's servers give them to its clients
// (config's call_*_timeout_ms).
var (
	// callReceiveTimeout is for the other side's devices to tell they ring,
	// callRingTimeout for an answer, callConnectTimeout for a connection, at
	// first or once it is lost.
	callReceiveTimeout = 20 * time.Second
	callRingTimeout    = 90 * time.Second
	callConnectTimeout = 30 * time.Second
	// callShown is how long a call that ended is told of.
	callShown = 3 * time.Second
)

const (
	// callRequestTimeout is for one request to Telegram.
	callRequestTimeout = 15 * time.Second
	// callOld is the age of an incoming call that nobody waits in any more:
	// an update missed meanwhile tells of it.
	callOld = 90 * time.Second
)

// callMedia is the connection of a call and its sound.
type callMedia interface {
	// receive takes a packet of signaling.
	receive(packet []byte)
	setMuted(bool)
	setSound(model.CallSound)
	weak() bool
	setCamera(bool)
	nextCamera()
	// cameras is how many there are, and why the one that was on went off.
	cameras() (int, error)
	// shown are the latest pictures of both sides.
	shown() (own, peer *image.RGBA)
	levels() (own, other float32)
	// problem is why the microphone gives nothing.
	problem() error
	close()
}

type callMediaConfig struct {
	key              []byte
	outgoing, direct bool
	servers          []tgcall.Server
	ffmpeg           string
	muted, camera    bool
	sound            model.CallSound
	signal           func([]byte)
	state            func(tgcall.State)
	// peer tells of the other side's microphone and camera, picture of each
	// new picture, and cameraLost of a camera that went off by itself.
	peer       func(muted, camera bool)
	picture    func()
	cameraLost func()
}

// callState is the account's call.
type callState struct {
	mu sync.Mutex
	model.Call
	// run counts the calls: what comes of an older one is not of this.
	run    int
	id     tg.InputPhoneCall
	user   int64
	ffmpeg string
	sound  model.CallSound
	// exchange makes the key; commitment is the hash of the caller's public
	// value, for the one who answers to check.
	exchange   *tgcall.Exchange
	commitment []byte
	media      callMedia
	// early is signaling that came before the media was open.
	early [][]byte
	// unknown are updates that came before Telegram's answer told the id of
	// the call made: one of them may be of it.
	unknown []tg.PhoneCallClass
	timer   *time.Timer

	// ringer is the ring heard now, 0 for none, and stopRing ends it; ringMu
	// is held while it changes, which takes the output's time.
	ringer   int
	ringMu   sync.Mutex
	stopRing func()

	// open is openCallMedia, or a test's, whose calls ring silently.
	open func(callMediaConfig) (callMedia, error)
}

// callChanged tells of a change of the call, and rings as it asks.
func (s *Store) callChanged() {
	s.changed()
	c := &s.call
	wanted := func() int {
		c.mu.Lock()
		defer c.mu.Unlock()
		switch {
		case c.open != nil:
		case c.State == model.CallIncoming:
			return 1
		case c.State == model.CallRinging:
			return 2
		}
		return 0
	}
	go func() {
		defer crash.Recover("ring of a call", nil)
		c.ringMu.Lock()
		defer c.ringMu.Unlock()
		want := wanted()
		if want == c.ringer {
			return
		}
		if c.stopRing != nil {
			c.stopRing()
			c.stopRing = nil
		}
		if c.ringer = want; want != 0 {
			c.stopRing = ringCall(want == 1)
		}
	}()
}

var _ model.Caller = (*Store)(nil)

// CanCall implements model.Caller.
func (s *Store) CanCall(chat int64) bool {
	if !callsSupported {
		return false
	}
	_, ok := s.callee(chat)
	return ok
}

// callee is the person of a chat, one who can be called.
func (s *Store) callee(chat int64) (peerRecord, bool) {
	h := s.history
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.peers[chat]
	switch {
	// A deleted account is one nobody can write to: Muted.
	case p.Kind != "user" || p.Hash == 0 || p.Rights.Self || p.Rights.Bot || p.Rights.Muted:
		return p, false
	case p.ID == serviceUser || p.ID == repliesUser || p.ID == verifyingUser:
		return p, false
	}
	return p, true
}

// Call implements model.Caller.
func (s *Store) Call() model.Call {
	c := &s.call
	c.mu.Lock()
	defer c.mu.Unlock()
	call := c.Call
	if c.media != nil {
		call.MicError, call.Weak = c.media.problem(), c.media.weak()
		var lost error
		if call.Cameras, lost = c.media.cameras(); lost != nil {
			call.Camera, call.CameraError = false, lost
		}
	}
	return call
}

// CallLevels implements model.Caller.
func (s *Store) CallLevels() (own, other float32) {
	c := &s.call
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.media == nil {
		return 0, 0
	}
	return c.media.levels()
}

// callAPI is what a call asks Telegram with, or nil.
func (s *Store) callAPI() (*tg.Client, context.Context) {
	h := s.history
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.api == nil || h.closing {
		return nil, nil
	}
	return h.api, h.ctx
}

// goCall runs a step of call run beside the caller, and ends the call if it
// fails.
func (s *Store) goCall(run int, step func(ctx context.Context, api *tg.Client) error) {
	h := s.history
	h.mu.Lock()
	api, ctx := h.api, h.ctx
	if api == nil || h.closing {
		h.mu.Unlock()
		s.finishCall(run, model.CallFailed, model.ErrCallConnection, false)
		return
	}
	h.wg.Go(func() {
		defer crash.Recover("call", func(*crash.Panic) { s.finishCall(run, model.CallFailed, model.ErrCallConnection, true) })
		ctx, cancel := context.WithTimeout(ctx, callRequestTimeout)
		defer cancel()
		if err := step(ctx, api); err != nil {
			s.finishCall(run, model.CallFailed, callError(err), true)
		}
	})
	h.mu.Unlock()
}

func callError(err error) error {
	switch {
	case tgerr.Is(err, "USER_PRIVACY_RESTRICTED", "USER_IS_BLOCKED", "PARTICIPANT_CALL_FAILED"):
		return errors.Join(model.ErrCallPrivacy, err)
	case tgerr.Is(err, "PARTICIPANT_VERSION_OUTDATED", "CALL_PROTOCOL_LAYER_INVALID", "CALL_PROTOCOL_COMPAT_LAYER_INVALID"):
		return errors.Join(model.ErrCallOldVersion, err)
	}
	return err
}

func callProtocol() tg.PhoneCallProtocol {
	return tg.PhoneCallProtocol{UDPP2P: true, UDPReflector: true, MinLayer: tgcall.MinLayer, MaxLayer: tgcall.MaxLayer, LibraryVersions: tgcall.Versions}
}

// begin makes the call given the account's, if it has none. The caller holds
// c.mu.
func (c *callState) begin(call model.Call) (run int, ok bool) {
	if c.Ongoing() {
		return 0, false
	}
	c.stopTimer()
	c.run++
	open := c.open
	run = c.run
	c.Call, c.id, c.user, c.exchange, c.commitment, c.media, c.ffmpeg = call, tg.InputPhoneCall{}, 0, nil, nil, nil, ""
	c.early, c.unknown = nil, nil
	c.open = open
	return run, true
}

func (c *callState) stopTimer() {
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

// after ends call run if it is no further in time. The caller holds c.mu.
func (s *Store) callAfter(run int, d time.Duration, end model.CallEnd, err error) {
	c := &s.call
	c.stopTimer()
	c.timer = time.AfterFunc(d, func() { s.finishCall(run, end, err, true) })
}

// StartCall implements model.Caller.
func (s *Store) StartCall(chat int64, video bool, ffmpeg string) {
	peer, ok := s.callee(chat)
	if !ok || !callsSupported {
		return
	}
	c := &s.call
	c.mu.Lock()
	run, ok := c.begin(model.Call{State: model.CallRequesting, Peer: chat, Name: peer.Name, Outgoing: true, Video: video, Camera: video})
	if !ok {
		c.mu.Unlock()
		return
	}
	c.user, c.ffmpeg = peer.ID, ffmpeg
	s.callAfter(run, callReceiveTimeout+callRequestTimeout, model.CallNoAnswer, nil)
	c.mu.Unlock()
	s.callChanged()
	s.goCall(run, func(ctx context.Context, api *tg.Client) error {
		exchange, err := newCallExchange(ctx, api)
		if err != nil {
			return err
		}
		res, err := api.PhoneRequestCall(ctx, &tg.PhoneRequestCallRequest{
			Video: video, UserID: peer.inputUser(), RandomID: int(rand.Int32()), GAHash: tgcall.Commitment(exchange.Public), Protocol: callProtocol(),
		})
		if err != nil {
			return err
		}
		waiting, ok := res.PhoneCall.(*tg.PhoneCallWaiting)
		if !ok {
			return errors.New("the call was not made")
		}
		s.rememberPeers(res.Users, nil)
		id := tg.InputPhoneCall{ID: waiting.ID, AccessHash: waiting.AccessHash}
		c.mu.Lock()
		if c.run != run || !c.Ongoing() {
			// It was ended meanwhile, when there was nothing to tell of yet.
			c.mu.Unlock()
			return s.discardCall(ctx, api, id, &tg.PhoneCallDiscardReasonMissed{}, 0)
		}
		c.id, c.exchange = id, exchange
		s.callAfter(run, callReceiveTimeout, model.CallNoAnswer, nil)
		unknown := c.unknown
		c.unknown = nil
		c.mu.Unlock()
		for _, u := range unknown {
			s.applyCall(u)
		}
		return nil
	})
}

// newCallExchange starts a key exchange in the group Telegram gives.
func newCallExchange(ctx context.Context, api *tg.Client) (*tgcall.Exchange, error) {
	res, err := api.MessagesGetDhConfig(ctx, &tg.MessagesGetDhConfigRequest{RandomLength: tgcall.KeySize})
	if err != nil {
		return nil, err
	}
	config, ok := res.(*tg.MessagesDhConfig)
	if !ok {
		return nil, errors.New("no group for the key exchange")
	}
	return tgcall.NewExchange(config.G, config.P, config.Random)
}

// AnswerCall implements model.Caller.
func (s *Store) AnswerCall(video bool, ffmpeg string) {
	c := &s.call
	c.mu.Lock()
	if c.State != model.CallIncoming {
		c.mu.Unlock()
		return
	}
	run, id := c.run, c.id
	c.State, c.ffmpeg, c.Camera = model.CallConnecting, ffmpeg, video
	s.callAfter(run, callConnectTimeout, model.CallFailed, model.ErrCallConnection)
	c.mu.Unlock()
	s.callChanged()
	s.goCall(run, func(ctx context.Context, api *tg.Client) error {
		exchange, err := newCallExchange(ctx, api)
		if err != nil {
			return err
		}
		c.mu.Lock()
		if c.run != run || !c.Ongoing() {
			c.mu.Unlock()
			return nil
		}
		// Before the request: the caller's answer may come first.
		c.exchange = exchange
		c.mu.Unlock()
		res, err := api.PhoneAcceptCall(ctx, &tg.PhoneAcceptCallRequest{Peer: id, GB: exchange.Public, Protocol: callProtocol()})
		if err != nil {
			return err
		}
		s.applyCall(res.PhoneCall)
		return nil
	})
}

// EndCall implements model.Caller.
func (s *Store) EndCall() {
	c := &s.call
	c.mu.Lock()
	run, ended := c.run, c.State == model.CallEnded
	if ended {
		c.stopTimer()
		c.Call = model.Call{}
	}
	c.mu.Unlock()
	if ended {
		s.callChanged()
		return
	}
	s.finishCall(run, model.CallHungUp, nil, true)
}

// SetCallMuted implements model.Caller.
func (s *Store) SetCallMuted(muted bool) {
	c := &s.call
	c.mu.Lock()
	media := c.media
	if !c.Ongoing() || c.Muted == muted {
		c.mu.Unlock()
		return
	}
	c.Muted = muted
	c.mu.Unlock()
	if media != nil {
		media.setMuted(muted)
	}
	s.callChanged()
}

// SetCallCamera implements model.Caller.
func (s *Store) SetCallCamera(on bool) {
	c := &s.call
	c.mu.Lock()
	if !c.Ongoing() || c.State == model.CallIncoming {
		c.mu.Unlock()
		return
	}
	c.Camera = on
	media := c.media
	c.mu.Unlock()
	if media != nil {
		media.setCamera(on)
	}
	s.callChanged()
}

// SetCallSound implements model.Caller.
func (s *Store) SetCallSound(sound model.CallSound) {
	c := &s.call
	c.mu.Lock()
	c.sound = sound
	media := c.media
	c.mu.Unlock()
	if media != nil {
		media.setSound(sound)
	}
}

// NextCallCamera implements model.Caller.
func (s *Store) NextCallCamera() {
	if media := s.callMedia(); media != nil {
		media.nextCamera()
	}
}

func (s *Store) callMedia() callMedia {
	c := &s.call
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.media
}

// CallPictures implements model.Caller.
func (s *Store) CallPictures() (own, peer *image.RGBA) {
	if media := s.callMedia(); media != nil {
		return media.shown()
	}
	return nil, nil
}

// WatchCall implements model.Caller.
func (s *Store) WatchCall(f func()) (stop func()) { return s.callWatch.add(f) }

// callWatchers are the windows that show the pictures of a call.
type callWatchers struct {
	mu  sync.Mutex
	all map[*func()]bool
}

func (w *callWatchers) add(f func()) (stop func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.all == nil {
		w.all = map[*func()]bool{}
	}
	key := &f
	w.all[key] = true
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.all, key)
	}
}

func (w *callWatchers) tell() {
	w.mu.Lock()
	all := slices.Collect(maps.Keys(w.all))
	w.mu.Unlock()
	for _, f := range all {
		(*f)()
	}
}

// finishCall ends call run, and tells Telegram if it does not know.
func (s *Store) finishCall(run int, end model.CallEnd, why error, tell bool) {
	c := &s.call
	c.mu.Lock()
	if c.run != run || !c.Ongoing() {
		c.mu.Unlock()
		return
	}
	state, outgoing, id, media := c.State, c.Outgoing, c.id, c.media
	if !c.Since.IsZero() {
		c.Duration = time.Since(c.Since)
	}
	c.State, c.End, c.Err, c.media, c.exchange, c.early, c.unknown = model.CallEnded, end, why, nil, nil, nil, nil
	seconds := int(c.Duration / time.Second)
	c.stopTimer()
	c.timer = time.AfterFunc(callShown, func() {
		c.mu.Lock()
		over := c.run == run && c.State == model.CallEnded
		if over {
			c.Call = model.Call{}
		}
		c.mu.Unlock()
		if over {
			s.callChanged()
		}
	})
	c.mu.Unlock()
	s.callChanged()

	api, ctx := s.callAPI()
	h := s.history
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		if media != nil {
			go media.close()
		}
		return
	}
	h.wg.Go(func() {
		defer crash.Recover("end of a call", nil)
		if media != nil {
			defer media.close()
		}
		if !tell || api == nil || id.ID == 0 {
			return
		}
		var reason tg.PhoneCallDiscardReasonClass = &tg.PhoneCallDiscardReasonHangup{}
		switch {
		case end == model.CallFailed:
			reason = &tg.PhoneCallDiscardReasonDisconnect{}
		case end == model.CallNoAnswer:
			reason = &tg.PhoneCallDiscardReasonMissed{}
		case state == model.CallIncoming:
			reason = &tg.PhoneCallDiscardReasonBusy{}
		case outgoing && (state == model.CallRequesting || state == model.CallRinging):
			reason = &tg.PhoneCallDiscardReasonMissed{}
		}
		ctx, cancel := context.WithTimeout(ctx, callRequestTimeout)
		defer cancel()
		_ = s.discardCall(ctx, api, id, reason, seconds)
	})
}

func (s *Store) discardCall(ctx context.Context, api *tg.Client, id tg.InputPhoneCall, reason tg.PhoneCallDiscardReasonClass, seconds int) error {
	updates, err := api.PhoneDiscardCall(ctx, &tg.PhoneDiscardCallRequest{Peer: id, Duration: seconds, Reason: reason})
	if err != nil {
		return err
	}
	// The message of the call in the history comes with it.
	return s.Handle(ctx, updates)
}

// applyCall follows updatePhoneCall, and the answers to a call's requests.
func (s *Store) applyCall(update tg.PhoneCallClass) {
	if !callsSupported {
		return
	}
	c := &s.call
	if u, ok := update.(*tg.PhoneCallRequested); ok {
		s.callRequested(u)
		return
	}
	c.mu.Lock()
	run := c.run
	if c.State == model.CallRequesting && c.id.ID == 0 && len(c.unknown) < 8 {
		c.unknown = append(c.unknown, update)
	}
	if !c.Ongoing() || c.id.ID == 0 || update.GetID() != c.id.ID {
		c.mu.Unlock()
		return
	}
	switch u := update.(type) {
	case *tg.PhoneCallWaiting:
		if u.ReceiveDate != 0 && c.State == model.CallRequesting {
			c.State = model.CallRinging
			s.callAfter(run, callRingTimeout, model.CallNoAnswer, nil)
		}
		c.mu.Unlock()
		s.callChanged()
	case *tg.PhoneCallAccepted:
		if !c.Outgoing || c.State != model.CallRequesting && c.State != model.CallRinging || c.exchange == nil {
			c.mu.Unlock()
			return
		}
		c.State = model.CallConnecting
		exchange, id := c.exchange, c.id
		s.callAfter(run, callConnectTimeout, model.CallFailed, model.ErrCallConnection)
		c.mu.Unlock()
		s.callChanged()
		s.goCall(run, func(ctx context.Context, api *tg.Client) error {
			key, fingerprint, err := exchange.Key(u.GB)
			if err != nil {
				return err
			}
			res, err := api.PhoneConfirmCall(ctx, &tg.PhoneConfirmCallRequest{Peer: id, GA: exchange.Public, KeyFingerprint: fingerprint, Protocol: callProtocol()})
			if err != nil {
				return err
			}
			call, ok := res.PhoneCall.(*tg.PhoneCall)
			if !ok {
				return errors.New("the call was not confirmed")
			}
			return s.connectCall(run, call, key, exchange.Public)
		})
	case *tg.PhoneCall:
		if c.Outgoing || c.State != model.CallConnecting || c.exchange == nil || c.media != nil {
			c.mu.Unlock()
			return
		}
		exchange, commitment := c.exchange, c.commitment
		c.exchange = nil // the update comes once
		c.mu.Unlock()
		s.goCall(run, func(context.Context, *tg.Client) error {
			if !bytes.Equal(tgcall.Commitment(u.GAOrB), commitment) {
				return errors.New("the caller changed its part of the key")
			}
			key, fingerprint, err := exchange.Key(u.GAOrB)
			if err != nil {
				return err
			}
			if fingerprint != u.KeyFingerprint {
				return errors.New("the two sides have different keys")
			}
			return s.connectCall(run, u, key, u.GAOrB)
		})
	case *tg.PhoneCallDiscarded:
		incoming := c.State == model.CallIncoming
		early := c.State == model.CallRequesting || c.State == model.CallRinging
		c.mu.Unlock()
		end := model.CallHungUp
		var err error
		switch u.Reason.(type) {
		case *tg.PhoneCallDiscardReasonBusy:
			end = model.CallBusy
		case *tg.PhoneCallDiscardReasonMissed:
			end = model.CallNoAnswer
		case *tg.PhoneCallDiscardReasonDisconnect:
			end, err = model.CallFailed, model.ErrCallConnection
		default:
			if early {
				end = model.CallBusy
			}
		}
		if incoming && end != model.CallNoAnswer {
			end = model.CallElsewhere
		}
		s.finishCall(run, end, err, false)
	default:
		c.mu.Unlock()
	}
}

// callRequested takes a call from a person, or tells that the account talks to
// another.
func (s *Store) callRequested(u *tg.PhoneCallRequested) {
	if time.Since(time.Unix(int64(u.Date), 0)) > callOld {
		return
	}
	id := tg.InputPhoneCall{ID: u.ID, AccessHash: u.AccessHash}
	chat := peerID(&tg.PeerUser{UserID: u.AdminID})
	h := s.history
	h.mu.Lock()
	name := h.peers[chat].Name
	h.mu.Unlock()
	c := &s.call
	c.mu.Lock()
	if c.id.ID == u.ID && c.State != model.CallNone {
		c.mu.Unlock()
		return
	}
	run, ok := c.begin(model.Call{State: model.CallIncoming, Peer: chat, Name: name, Video: u.Video})
	if ok {
		c.id, c.user, c.commitment = id, u.AdminID, u.GAHash
		s.callAfter(run, callRingTimeout, model.CallNoAnswer, nil)
	}
	c.mu.Unlock()
	api, ctx := s.callAPI()
	if api == nil {
		return
	}
	if ok {
		s.callChanged()
		if f := s.notices.Load(); f != nil && !phone.Rings {
			// A muted chat calls all the same.
			(*f)(model.MessageNotice{
				Chat:    model.Chat{ID: chat, Kind: model.KindUser, Title: name},
				Message: model.Preview{Service: &model.Message{Kind: model.MessageService, Service: &model.ServiceAction{Kind: model.ServicePhoneCall}}},
			})
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return
	}
	h.wg.Go(func() {
		defer crash.Recover("incoming call", nil)
		ctx, cancel := context.WithTimeout(ctx, callRequestTimeout)
		defer cancel()
		if !ok {
			_ = s.discardCall(ctx, api, id, &tg.PhoneCallDiscardReasonBusy{}, 0)
			return
		}
		// The caller hears it ring from here on.
		if _, err := api.PhoneReceivedCall(ctx, id); err != nil {
			s.finishCall(run, model.CallFailed, callError(err), false)
		}
	})
}

// connectCall opens the media of call run, which both sides confirmed.
func (s *Store) connectCall(run int, call *tg.PhoneCall, key, callerPublic []byte) error {
	c := &s.call
	c.mu.Lock()
	if c.run != run || !c.Ongoing() || c.media != nil {
		c.mu.Unlock()
		return nil
	}
	c.Emoji = tgcall.Emoji(key, callerPublic)
	id, open := c.id, c.open
	if open == nil {
		open = openCallMedia
	}
	cfg := callMediaConfig{
		key: key, outgoing: c.Outgoing, direct: call.P2PAllowed, servers: callServers(call.Connections), ffmpeg: c.ffmpeg, muted: c.Muted, camera: c.Camera, sound: c.sound,
		signal:     func(packet []byte) { s.sendSignal(id, packet) },
		state:      func(state tgcall.State) { s.callConnection(run, state) },
		peer:       func(muted, camera bool) { s.callPeer(run, muted, camera) },
		picture:    s.callWatch.tell,
		cameraLost: s.callChanged,
	}
	c.mu.Unlock()
	media, err := open(cfg)
	if err != nil {
		return errors.Join(model.ErrCallConnection, err)
	}
	c.mu.Lock()
	if c.run != run || !c.Ongoing() {
		c.mu.Unlock()
		media.close()
		return nil
	}
	c.media = media
	early, muted, camera, sound := c.early, c.Muted, c.Camera, c.sound
	c.early = nil
	c.mu.Unlock()
	if muted != cfg.muted {
		media.setMuted(muted)
	}
	if camera != cfg.camera {
		media.setCamera(camera)
	}
	if sound != cfg.sound {
		media.setSound(sound)
	}
	for _, packet := range early {
		media.receive(packet)
	}
	s.callChanged()
	return nil
}

// callServers are the servers Telegram gives a call. The reflectors are
// numbered by the order of their identifiers, on which both sides agree.
func callServers(connections []tg.PhoneConnectionClass) []tgcall.Server {
	var ids []int64
	for _, c := range connections {
		if c, ok := c.(*tg.PhoneConnection); ok {
			ids = append(ids, c.ID)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	var servers []tgcall.Server
	for _, c := range connections {
		switch c := c.(type) {
		case *tg.PhoneConnection:
			at, _ := slices.BinarySearch(ids, c.ID)
			if host := cmp.Or(c.IP, c.Ipv6); !c.TCP && host != "" && len(c.PeerTag) == 16 && at < 255 {
				servers = append(servers, tgcall.Server{ID: uint8(at + 1), Host: host, Port: c.Port, Tag: c.PeerTag})
			}
		case *tg.PhoneConnectionWebrtc:
			if host := cmp.Or(c.IP, c.Ipv6); host != "" {
				servers = append(servers, tgcall.Server{Host: host, Port: c.Port, STUN: c.Stun, TURN: c.Turn, Username: c.Username, Password: c.Password})
			}
		}
	}
	return servers
}

// sendSignal passes a packet of signaling on. The connection sends them one
// after another.
func (s *Store) sendSignal(id tg.InputPhoneCall, packet []byte) {
	api, ctx := s.callAPI()
	if api == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, callRequestTimeout)
	defer cancel()
	_, _ = api.PhoneSendSignalingData(ctx, &tg.PhoneSendSignalingDataRequest{Peer: id, Data: packet})
}

// maxEarlySignals bounds the packets kept until the media is open.
const maxEarlySignals = 64

// applySignal follows updatePhoneCallSignalingData.
func (s *Store) applySignal(u *tg.UpdatePhoneCallSignalingData) {
	c := &s.call
	c.mu.Lock()
	if !c.Ongoing() || c.id.ID != u.PhoneCallID {
		c.mu.Unlock()
		return
	}
	media := c.media
	if media == nil && len(c.early) < maxEarlySignals {
		c.early = append(c.early, u.Data)
	}
	c.mu.Unlock()
	if media != nil {
		media.receive(u.Data)
	}
}

func (s *Store) callConnection(run int, state tgcall.State) {
	if state == tgcall.Failed {
		s.finishCall(run, model.CallFailed, model.ErrCallConnection, true)
		return
	}
	c := &s.call
	c.mu.Lock()
	if c.run != run || !c.Ongoing() {
		c.mu.Unlock()
		return
	}
	switch state {
	case tgcall.Connected:
		c.stopTimer()
		c.State = model.CallActive
		if c.Since.IsZero() {
			c.Since = time.Now()
		}
	case tgcall.Lost:
		c.State = model.CallLost
		s.callAfter(run, callConnectTimeout, model.CallFailed, model.ErrCallConnection)
	}
	c.mu.Unlock()
	s.callChanged()
}

func (s *Store) callPeer(run int, muted, camera bool) {
	c := &s.call
	c.mu.Lock()
	of := c.run == run && c.Ongoing() && (c.PeerMuted != muted || c.PeerCamera != camera)
	if of {
		c.PeerMuted, c.PeerCamera = muted, camera
	}
	c.mu.Unlock()
	if of {
		s.callChanged()
	}
}
