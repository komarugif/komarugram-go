// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

// Package tgcall is the media connection of a Telegram call between two
// people, as tgcalls makes it: its signaling, encrypted by the key of the
// call and passed on by Telegram, and WebRTC (pion) between the two sides,
// straight or through Telegram's reflectors. Asking for the call and its
// states are the caller's (internal/messenger/tgstore), and so are the sound
// and the pictures: Opus and VP8 packets go in and out here.
//
// It speaks the version 2 of tgcalls' signaling, the one of its versions
// 8.0.0 and 9.0.0, which every client of Telegram offers beside the newer.
//
// The wire formats are those of github.com/TelegramMessenger/tgcalls, whose
// code is not used here; gotd's telegram/calls was a help to start from.
package tgcall

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/transport/v4"
	"github.com/pion/transport/v4/stdnet"
	"github.com/pion/webrtc/v4"
)

// Versions are the versions of tgcalls to offer, the best first.
var Versions = []string{"9.0.0", "8.0.0"}

// MinLayer and MaxLayer are of an older protocol, and the same everywhere.
const (
	MinLayer = 65
	MaxLayer = 92
)

// Server is one the call may go through.
type Server struct {
	// ID is a reflector's number in the call: its place, from 1, among the
	// identifiers of all in order. Other servers have 0.
	ID   uint8
	Host string
	Port int
	// Tag is a reflector's, of 16 bytes.
	Tag []byte
	// STUN and TURN are what a server that is no reflector does, and
	// Username and Password are for its TURN.
	STUN, TURN         bool
	Username, Password string
}

// State is how the connection is.
type State int

const (
	Connecting State = iota
	Connected
	// Lost is a connection that may come back.
	Lost
	Failed
)

// Config is what a connection needs.
type Config struct {
	Key []byte
	// Outgoing is whether this side called.
	Outgoing bool
	// Direct allows a connection straight to the other side, which then
	// learns this one's address. Without it only the reflectors are used.
	Direct  bool
	Servers []Server

	// The functions below are called from goroutines of the connection, each
	// from one at a time, and may take their time but not call Close.

	// Signal passes a packet of signaling to the other side.
	Signal func([]byte)
	State  func(State)
	// Media tells of the other side's microphone and camera.
	Media func(MediaState)
	// Audio and Video take the packets the other side sends.
	Audio, Video func(*rtp.Packet)
	// KeyFrame asks for a picture of the video that needs none before it.
	KeyFrame func()

	// network is a test's.
	network transport.Net
}

// Conn is the connection of a call.
type Conn struct {
	cfg   Config
	crypt *crypt

	api      *webrtc.API
	gatherer *webrtc.ICEGatherer
	ice      *webrtc.ICETransport
	dtls     *webrtc.DTLSTransport
	sctp     *webrtc.SCTPTransport
	places   *places
	bridges  []*bridge
	ownAt    map[netip.Addr]place

	// signals and events are sent in their order, each by its goroutine.
	signals, events *queue

	mu          sync.Mutex
	negotiation *negotiation
	started     bool // the other side's setup came
	early       []candidate
	secure      bool // DTLS is up
	closed      bool
	state       State
	senders     map[uint32]*sender
	receivers   map[uint32]*webrtc.RTPReceiver
	data        *webrtc.DataChannel
	dataOpen    bool
	own         MediaState
	wg          sync.WaitGroup
}

type sender struct {
	*webrtc.RTPSender
	track *webrtc.TrackLocalStaticRTP
}

// ErrClosed is returned by a connection that was closed.
var ErrClosed = errors.New("the call is over")

// Dial starts a connection. What it comes to is told by cfg's functions.
func Dial(cfg Config) (*Conn, error) {
	if len(cfg.Key) != KeySize {
		return nil, fmt.Errorf("a call's key has %d bytes, not %d", KeySize, len(cfg.Key))
	}
	c := &Conn{
		cfg: cfg, crypt: newCrypt(cfg.Key, cfg.Outgoing), negotiation: newNegotiation(cfg.Outgoing), places: newPlaces(),
		ownAt: map[netip.Addr]place{}, senders: map[uint32]*sender{}, receivers: map[uint32]*webrtc.RTPReceiver{},
		signals: newQueue(), events: newQueue(), own: MediaState{Video: VideoOff, Screen: VideoOff},
	}
	if err := c.open(); err != nil {
		c.Close()
		return nil, err
	}
	if cfg.Outgoing {
		c.sendSetup("actpass")
		c.mu.Lock()
		c.offer()
		c.mu.Unlock()
	}
	return c, nil
}

func (c *Conn) open() error {
	if c.cfg.network == nil {
		n, err := stdnet.NewNet()
		if err != nil {
			return err
		}
		c.cfg.network = n
	}
	engine, registry := &webrtc.MediaEngine{}, &interceptor.Registry{}
	if err := codecs(engine); err != nil {
		return err
	}
	if err := webrtc.RegisterDefaultInterceptors(engine, registry); err != nil {
		return err
	}
	var settings webrtc.SettingEngine
	settings.LoggerFactory = quiet{}
	settings.SetNet(outside{c.cfg.network})
	// Told lost after 5 s of silence, and given up after 20, as tgcalls does.
	settings.SetICETimeouts(5*time.Second, 20*time.Second, 2*time.Second)
	settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6})
	// A reflector's place is in use as soon as it is known, and left for a
	// straight way found within this time.
	settings.SetRelayAcceptanceMinWait(time.Second)
	c.api = webrtc.NewAPI(webrtc.WithMediaEngine(engine), webrtc.WithInterceptorRegistry(registry), webrtc.WithSettingEngine(settings))

	options := webrtc.ICEGatherOptions{ICEGatherPolicy: webrtc.ICETransportPolicyAll}
	if !c.cfg.Direct {
		options.ICEGatherPolicy = webrtc.ICETransportPolicyRelay
	}
	for _, s := range c.cfg.Servers {
		addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
		if len(s.Tag) > 0 {
			b, err := newBridge(c.cfg.network, s, c.places)
			if err != nil {
				return err
			}
			c.bridges = append(c.bridges, b)
			if a, ok := c.places.address(b.own); ok {
				c.ownAt[a] = b.own
			}
			options.ICEServers = append(options.ICEServers, webrtc.ICEServer{URLs: []string{"turn:" + b.addr + "?transport=udp"}, Username: b.user, Credential: b.password})
		}
		if s.STUN && c.cfg.Direct {
			options.ICEServers = append(options.ICEServers, webrtc.ICEServer{URLs: []string{"stun:" + addr}})
		}
		if s.TURN {
			options.ICEServers = append(options.ICEServers, webrtc.ICEServer{URLs: []string{"turn:" + addr + "?transport=udp"}, Username: s.Username, Credential: s.Password})
		}
	}
	var err error
	if c.gatherer, err = c.api.NewICEGatherer(options); err != nil {
		return err
	}
	c.ice = c.api.NewICETransport(c.gatherer)
	if c.dtls, err = c.api.NewDTLSTransport(c.ice, nil); err != nil {
		return err
	}
	c.sctp = c.api.NewSCTPTransport(c.dtls)
	c.sctp.OnDataChannel(c.useData)
	c.gatherer.OnLocalCandidate(func(found *webrtc.ICECandidate) {
		if found != nil {
			c.sendCandidate(*found)
		}
	})
	c.ice.OnConnectionStateChange(func(s webrtc.ICETransportState) {
		switch s {
		case webrtc.ICETransportStateConnected, webrtc.ICETransportStateCompleted:
			c.mu.Lock()
			secure := c.secure
			c.mu.Unlock()
			if secure {
				c.setState(Connected)
			}
		case webrtc.ICETransportStateDisconnected:
			c.setState(Lost)
		case webrtc.ICETransportStateFailed:
			c.setState(Failed)
		}
	})
	return c.gatherer.Gather()
}

func codecs(engine *webrtc.MediaEngine) error {
	opus := webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2, SDPFmtpLine: "minptime=10;useinbandfec=1", RTCPFeedback: []webrtc.RTCPFeedback{{Type: "transport-cc"}}}
	err := []error{
		engine.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: opus, PayloadType: payloadOpus}, webrtc.RTPCodecTypeAudio),
		engine.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: vp8(), PayloadType: payloadVP8}, webrtc.RTPCodecTypeVideo),
		engine.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=100"}, PayloadType: payloadRTX}, webrtc.RTPCodecTypeVideo),
	}
	for _, uri := range []string{uriTime, uriTransport} {
		err = append(err, engine.RegisterHeaderExtension(webrtc.RTPHeaderExtensionCapability{URI: uri}, webrtc.RTPCodecTypeAudio))
	}
	for _, uri := range []string{uriTime, uriTransport, uriRotation} {
		err = append(err, engine.RegisterHeaderExtension(webrtc.RTPHeaderExtensionCapability{URI: uri}, webrtc.RTPCodecTypeVideo))
	}
	return errors.Join(err...)
}

func vp8() webrtc.RTPCodecCapability {
	return webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000, RTCPFeedback: []webrtc.RTCPFeedback{
		{Type: "goog-remb"}, {Type: "transport-cc"}, {Type: "ccm", Parameter: "fir"}, {Type: "nack"}, {Type: "nack", Parameter: "pli"},
	}}
}

// setState tells of a state once.
func (c *Conn) setState(s State) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.state == s || c.state == Failed {
		return
	}
	c.state = s
	c.events.do(func() { c.cfg.State(s) })
}

// send encrypts a message of signaling and passes it on.
func (c *Conn) send(m any) {
	packet := c.crypt.seal(encode(m))
	c.signals.do(func() { c.cfg.Signal(packet) })
}

func (c *Conn) sendSetup(role string) {
	ice, err := c.gatherer.GetLocalParameters()
	dtls, err2 := c.dtls.GetLocalParameters()
	if err != nil || err2 != nil || len(dtls.Fingerprints) == 0 {
		c.setState(Failed)
		return
	}
	f := dtls.Fingerprints[0]
	c.send(&setup{Ufrag: ice.UsernameFragment, Pwd: ice.Password, Fingerprints: []fingerprint{{Hash: f.Algorithm, Setup: role, Fingerprint: strings.ToUpper(f.Value)}}})
}

// offer offers the streams, if there is something new. c.mu is held.
func (c *Conn) offer() {
	if m := c.negotiation.offer(); m != nil {
		c.send(m)
	}
}

func (c *Conn) sendCandidate(found webrtc.ICECandidate) {
	if a, err := netip.ParseAddr(found.Address); err == nil {
		if own, ok := c.ownAt[a.Unmap()]; ok {
			found.Address = own.name()
			for _, b := range c.bridges {
				if b.own == own {
					found.Port = uint16(b.to.Port)
				}
			}
		}
	}
	// The base of a candidate is told to no one: of a reflector's it is of
	// the loopback, and of others an address inside the user's network.
	// It is written here, as pion writes none with a name in it.
	line := fmt.Sprintf("candidate:%s 1 udp %d %s %d typ %s", found.Foundation, found.Priority, found.Address, found.Port, found.Typ)
	if found.Typ != webrtc.ICECandidateTypeHost {
		line += " raddr 0.0.0.0 rport 0"
	}
	c.send(&candidates{Candidates: []candidate{{SDP: line}}})
}

// Receive takes a packet of signaling from the other side.
func (c *Conn) Receive(packet []byte) error {
	messages, err := c.crypt.open(packet)
	for _, data := range messages {
		m, parseErr := parse(data)
		err = errors.Join(err, parseErr, c.handle(m))
	}
	if acks := c.crypt.sealAcks(); acks != nil {
		c.signals.do(func() { c.cfg.Signal(acks) })
	}
	return err
}

func (c *Conn) handle(m any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	switch m := m.(type) {
	case *setup:
		return c.start(m)
	case *candidates:
		if !c.started {
			// Bounded, as the other side sends them.
			c.early = append(c.early, m.Candidates[:min(len(m.Candidates), maxPlaces-min(len(c.early), maxPlaces))]...)
			return nil
		}
		for _, found := range m.Candidates {
			c.addCandidate(found)
		}
	case *channels:
		if answer := c.negotiation.receive(m); answer != nil {
			c.send(answer)
		}
		c.offer()
		c.wire()
	case *MediaState:
		state := *m
		c.events.do(func() { c.cfg.Media(state) })
	}
	return nil
}

// start connects, once the other side told how. c.mu is held.
func (c *Conn) start(m *setup) error {
	if c.started {
		return nil
	}
	if len(m.Fingerprints) == 0 {
		// Without it anyone on the way could take the other's part.
		return fmt.Errorf("%w: no fingerprint", errSignal)
	}
	c.started = true
	f := m.Fingerprints[0]
	theirs := webrtc.DTLSRoleClient
	switch {
	case f.Setup == "passive", f.Setup != "active" && c.cfg.Outgoing:
		theirs = webrtc.DTLSRoleServer
	}
	role := webrtc.ICERoleControlled
	if c.cfg.Outgoing {
		role = webrtc.ICERoleControlling
	} else {
		c.sendSetup("passive")
	}
	remote := webrtc.ICEParameters{UsernameFragment: m.Ufrag, Password: m.Pwd}
	certificate := []webrtc.DTLSFingerprint{{Algorithm: f.Hash, Value: strings.ToLower(f.Fingerprint)}}
	for _, found := range c.early {
		c.addCandidate(found)
	}
	c.early = nil
	c.wg.Go(func() {
		if c.ice.Start(c.gatherer, remote, &role) != nil || c.dtls.Start(webrtc.DTLSParameters{Role: theirs, Fingerprints: certificate}) != nil {
			c.setState(Failed)
			return
		}
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		c.secure = true
		c.offer()
		c.wire()
		c.mu.Unlock()
		c.setState(Connected)
		c.openData()
	})
	return nil
}

// addCandidate adds an address of the other side. c.mu is held.
func (c *Conn) addCandidate(found candidate) {
	fields := strings.Fields(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(found.SDP), "a="), "candidate:"))
	if len(fields) < 8 {
		return
	}
	if at, ok := parsePlace(fields[4]); ok {
		a, ok := c.places.address(at)
		if !ok {
			return
		}
		fields[4], fields[5] = a.String(), strconv.Itoa(placePort)
	} else if a, err := netip.ParseAddr(fields[4]); err != nil || placeholders.Contains(a.Unmap()) {
		// A name is not looked up: its owner would learn this side's address.
		return
	}
	parsed, err := ice.UnmarshalCandidate(strings.Join(fields, " "))
	if err != nil || parsed.NetworkType().IsTCP() {
		return
	}
	kinds := map[ice.CandidateType]webrtc.ICECandidateType{
		ice.CandidateTypeHost: webrtc.ICECandidateTypeHost, ice.CandidateTypeServerReflexive: webrtc.ICECandidateTypeSrflx,
		ice.CandidateTypePeerReflexive: webrtc.ICECandidateTypePrflx, ice.CandidateTypeRelay: webrtc.ICECandidateTypeRelay,
	}
	out := &webrtc.ICECandidate{
		Foundation: parsed.Foundation(), Priority: parsed.Priority(), Address: parsed.Address(), Protocol: webrtc.ICEProtocolUDP,
		Port: uint16(parsed.Port()), Component: 1, Typ: kinds[parsed.Type()],
	}
	if out.Typ != webrtc.ICECandidateTypeHost {
		out.RelatedAddress = "0.0.0.0"
	}
	_ = c.ice.AddRemoteCandidate(out)
}

// wire makes the senders and the receivers of the streams agreed on. c.mu is
// held.
func (c *Conn) wire() {
	if !c.secure {
		return
	}
	for _, m := range c.negotiation.sends {
		if c.senders[m.ssrc] == nil {
			if err := c.addSender(m); err != nil {
				c.events.do(func() { c.cfg.State(Failed) })
				return
			}
		}
	}
	for _, m := range c.negotiation.takes {
		if c.receivers[m.ssrc] == nil {
			c.addReceiver(m)
		}
	}
	// What the other side sends no longer is let go of.
	for ssrc, r := range c.receivers {
		kept := false
		for _, m := range c.negotiation.takes {
			kept = kept || m.ssrc == ssrc
		}
		if !kept {
			delete(c.receivers, ssrc)
			go r.Stop()
		}
	}
	c.tellMedia()
}

func (c *Conn) addSender(m media) error {
	codec, name := webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "audio"
	if m.video {
		codec, name = vp8(), "video"
	}
	track, err := webrtc.NewTrackLocalStaticRTP(codec, name, "call")
	if err != nil {
		return err
	}
	s, err := c.api.NewRTPSender(track, c.dtls)
	if err != nil {
		return err
	}
	coding := webrtc.RTPCodingParameters{SSRC: webrtc.SSRC(m.ssrc), PayloadType: webrtc.PayloadType(m.payload)}
	if m.rtx != 0 {
		coding.RTX = webrtc.RTPRtxParameters{SSRC: webrtc.SSRC(m.rtx)}
	}
	if err := s.Send(webrtc.RTPSendParameters{Encodings: []webrtc.RTPEncodingParameters{{RTPCodingParameters: coding}}}); err != nil {
		return err
	}
	c.senders[m.ssrc] = &sender{RTPSender: s, track: track}
	c.wg.Go(func() {
		for {
			packets, _, err := s.ReadRTCP()
			if err != nil {
				return
			}
			for _, p := range packets {
				switch p.(type) {
				case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
					if m.video && c.cfg.KeyFrame != nil {
						c.events.do(c.cfg.KeyFrame)
					}
				}
			}
		}
	})
	return nil
}

func (c *Conn) addReceiver(m media) {
	kind, take := webrtc.RTPCodecTypeAudio, c.cfg.Audio
	if m.video {
		kind, take = webrtc.RTPCodecTypeVideo, c.cfg.Video
	}
	r, err := c.api.NewRTPReceiver(kind, c.dtls)
	if err != nil {
		return
	}
	coding := webrtc.RTPCodingParameters{SSRC: webrtc.SSRC(m.ssrc)}
	if m.rtx != 0 {
		coding.RTX = webrtc.RTPRtxParameters{SSRC: webrtc.SSRC(m.rtx)}
	}
	if err := r.Receive(webrtc.RTPReceiveParameters{Encodings: []webrtc.RTPDecodingParameters{{RTPCodingParameters: coding}}}); err != nil {
		return
	}
	c.receivers[m.ssrc] = r
	c.wg.Go(func() {
		for {
			if _, _, err := r.ReadRTCP(); err != nil {
				return
			}
		}
	})
	c.wg.Go(func() {
		for {
			p, _, err := r.Track().ReadRTP()
			if err != nil {
				return
			}
			if take != nil && p.PayloadType == m.payload {
				take(p)
			}
		}
	})
}

// AskKeyFrame asks the other side for a picture that needs none before it.
func (c *Conn) AskKeyFrame() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || !c.secure {
		return
	}
	for _, m := range c.negotiation.takes {
		if m.video {
			_, _ = c.dtls.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: m.ssrc}})
		}
	}
}

// WriteAudio and WriteVideo send a packet of Opus or of VP8: its sequence
// number, time, marker and payload are the caller's. One that nobody takes
// yet is dropped.
func (c *Conn) WriteAudio(p *rtp.Packet) error { return c.write(p, false) }
func (c *Conn) WriteVideo(p *rtp.Packet) error { return c.write(p, true) }

func (c *Conn) write(p *rtp.Packet, video bool) error {
	c.mu.Lock()
	m := c.negotiation.audio
	if video {
		m = c.negotiation.video
	}
	s, closed := c.senders[m.ssrc], c.closed
	if video && !c.negotiation.wantVideo {
		s = nil
	}
	c.mu.Unlock()
	switch {
	case closed:
		return ErrClosed
	case s == nil:
		return nil
	}
	return s.track.WriteRTP(p)
}

// SetMedia tells the other side of this one's microphone and camera, and
// offers the video when it is first on.
func (c *Conn) SetMedia(state MediaState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if state.Video == "" {
		state.Video = VideoOff
	}
	if state.Screen == "" {
		state.Screen = VideoOff
	}
	c.own = state
	if state.Video == VideoOn {
		c.negotiation.setVideo(true)
		c.offer()
	}
	c.tellMedia()
}

// tellMedia sends the state, which goes by the data channel, as soon as there
// is one. c.mu is held.
func (c *Conn) tellMedia() {
	if c.dataOpen {
		own := c.own
		text, data := string(encode(&own)), c.data
		c.signals.do(func() { _ = data.SendText(text) })
	}
}

// openData starts the data channel, which the caller opens.
func (c *Conn) openData() {
	if err := c.sctp.Start(webrtc.SCTPCapabilities{MaxMessageSize: 64 << 10}); err != nil {
		// The call goes on: only the states of its media are not told.
		return
	}
	if !c.cfg.Outgoing {
		return
	}
	var stream uint16
	d, err := c.api.NewDataChannel(c.sctp, &webrtc.DataChannelParameters{Label: "data", ID: &stream, Ordered: true})
	if err == nil {
		c.useData(d)
	}
}

func (c *Conn) useData(d *webrtc.DataChannel) {
	d.OnMessage(func(m webrtc.DataChannelMessage) {
		if len(m.Data) > maxSignal {
			return
		}
		if parsed, err := parse(m.Data); err == nil {
			_ = c.handle(parsed)
		}
	})
	d.OnOpen(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.closed {
			c.data, c.dataOpen = d, true
			c.tellMedia()
		}
	})
}

// Close ends the connection. None of cfg's functions is called once it
// returned.
func (c *Conn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	senders, receivers := c.senders, c.receivers
	c.mu.Unlock()
	for _, s := range senders {
		_ = s.Stop()
	}
	for _, r := range receivers {
		_ = r.Stop()
	}
	if c.sctp != nil {
		_ = c.sctp.Stop()
	}
	if c.dtls != nil {
		_ = c.dtls.Stop()
	}
	if c.ice != nil {
		_ = c.ice.GracefulStop()
	}
	if c.gatherer != nil {
		_ = c.gatherer.GracefulClose()
	}
	for _, b := range c.bridges {
		b.close()
	}
	c.wg.Wait()
	c.signals.close()
	c.events.close()
	return nil
}

// queue runs functions one after another, in the order they came.
type queue struct {
	mu      sync.Mutex
	wake    *sync.Cond
	waiting []func()
	closed  bool
	done    chan struct{}
}

func newQueue() *queue {
	q := &queue{done: make(chan struct{})}
	q.wake = sync.NewCond(&q.mu)
	go q.run()
	return q
}

func (q *queue) run() {
	defer close(q.done)
	q.mu.Lock()
	defer q.mu.Unlock()
	for {
		for len(q.waiting) == 0 && !q.closed {
			q.wake.Wait()
		}
		if q.closed {
			return
		}
		f := q.waiting[0]
		q.waiting = q.waiting[1:]
		q.mu.Unlock()
		f()
		q.mu.Lock()
	}
}

func (q *queue) do(f func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.closed {
		q.waiting = append(q.waiting, f)
		q.wake.Signal()
	}
}

// close drops what waits and lets the one running end.
func (q *queue) close() {
	q.mu.Lock()
	q.closed = true
	q.wake.Signal()
	q.mu.Unlock()
	<-q.done
}
