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
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/datachannel"
	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/cc"
	"github.com/pion/interceptor/pkg/gcc"
	"github.com/pion/interceptor/pkg/nack"
	"github.com/pion/interceptor/pkg/report"
	"github.com/pion/interceptor/pkg/twcc"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/sctp"
	"github.com/pion/stun/v3"
	network "github.com/pion/transport/v4"
	"github.com/pion/transport/v4/stdnet"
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
	// Bitrate tells how many bits a second the network takes, as that changes.
	Bitrate func(int)

	// network is a test's.
	network network.Net
}

// Conn is the connection of a call.
type Conn struct {
	cfg   Config
	crypt *crypt
	ctx   context.Context
	stop  context.CancelFunc

	agent       *ice.Agent
	certificate tls.Certificate
	fingerprint string
	places      *places
	bridges     []*bridge
	ownAt       map[netip.Addr]place

	// chain are the interceptors, which see all the streams: rtcp sends their
	// reports, and reports reads the other side's.
	chain   interceptor.Interceptor
	rtcp    interceptor.RTCPWriter
	reports interceptor.RTCPReader
	report  []byte // what reports reads

	// signals and events are sent in their order, each by its goroutine.
	signals, events *queue

	mu          sync.Mutex
	negotiation *negotiation
	started     bool // the other side's setup came
	early       []candidate
	way         *transport // nil before ICE has one
	secure      bool       // DTLS is up
	closed      bool
	state       State
	senders     map[uint32]interceptor.RTPWriter
	takes       map[uint32]*taken
	data        *datachannel.DataChannel
	own         MediaState
	wg          sync.WaitGroup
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
		ownAt: map[netip.Addr]place{}, senders: map[uint32]interceptor.RTPWriter{}, takes: map[uint32]*taken{},
		signals: newQueue(), events: newQueue(), own: MediaState{Video: VideoOff, Screen: VideoOff},
	}
	c.ctx, c.stop = context.WithCancel(context.Background())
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

func (c *Conn) open() (err error) {
	if c.certificate, c.fingerprint, err = certificate(); err != nil {
		return err
	}
	if err := c.intercept(); err != nil {
		return err
	}
	if c.cfg.network == nil {
		if c.cfg.network, err = stdnet.NewNet(); err != nil {
			return err
		}
	}
	// Told lost after 5 s of silence, and given up after 20, as tgcalls does.
	lost, failed, alive := 5*time.Second, 20*time.Second, 2*time.Second
	// A reflector's place is in use as soon as it is known, and left for a
	// straight way found within this time.
	relay := time.Second
	config := &ice.AgentConfig{
		NetworkTypes: []ice.NetworkType{ice.NetworkTypeUDP4, ice.NetworkTypeUDP6}, MulticastDNSMode: ice.MulticastDNSModeDisabled,
		DisconnectedTimeout: &lost, FailedTimeout: &failed, KeepaliveInterval: &alive, RelayAcceptanceMinWait: &relay,
		CandidateTypes: []ice.CandidateType{ice.CandidateTypeRelay}, Net: outside{c.cfg.network}, LoggerFactory: quiet{},
	}
	if c.cfg.Direct {
		config.CandidateTypes = []ice.CandidateType{ice.CandidateTypeHost, ice.CandidateTypeServerReflexive, ice.CandidateTypeRelay}
	}
	add := func(kind stun.SchemeType, host string, port int, user, password string) {
		config.Urls = append(config.Urls, &stun.URI{Scheme: kind, Host: host, Port: port, Username: user, Password: password, Proto: stun.ProtoTypeUDP})
	}
	for _, s := range c.cfg.Servers {
		if len(s.Tag) > 0 {
			b, err := newBridge(c.cfg.network, s, c.places)
			if err != nil {
				return err
			}
			c.bridges = append(c.bridges, b)
			if a, ok := c.places.address(b.own); ok {
				c.ownAt[a] = b.own
			}
			at := netip.MustParseAddrPort(b.addr)
			add(stun.SchemeTypeTURN, at.Addr().String(), int(at.Port()), b.user, b.password)
		}
		if s.STUN && c.cfg.Direct {
			add(stun.SchemeTypeSTUN, s.Host, s.Port, "", "")
		}
		if s.TURN {
			add(stun.SchemeTypeTURN, s.Host, s.Port, s.Username, s.Password)
		}
	}
	if c.agent, err = ice.NewAgent(config); err != nil {
		return err
	}
	return errors.Join(
		c.agent.OnCandidate(func(found ice.Candidate) {
			if found != nil {
				c.sendCandidate(found)
			}
		}),
		c.agent.OnConnectionStateChange(func(s ice.ConnectionState) {
			switch s {
			case ice.ConnectionStateConnected, ice.ConnectionStateCompleted:
				c.mu.Lock()
				secure := c.secure
				c.mu.Unlock()
				if secure {
					c.setState(Connected)
				}
			case ice.ConnectionStateDisconnected:
				c.setState(Lost)
			case ice.ConnectionStateFailed:
				c.setState(Failed)
			}
		}),
		c.agent.GatherCandidates(),
	)
}

// The bits a second of the pictures: what they start with, and what the network
// may bring them to.
const (
	StartBitrate = 500_000
	leastBitrate = 60_000
	mostBitrate  = 1_500_000
)

// intercept makes what sees to the streams on their way: lost packets asked for
// and sent again, reports, and the measuring of the network both ways, by the
// transport's numbers of packets.
func (c *Conn) intercept() error {
	estimate, err := cc.NewInterceptor(func() (cc.BandwidthEstimator, error) {
		return gcc.NewSendSideBWE(gcc.SendSideBWEInitialBitrate(StartBitrate), gcc.SendSideBWEMinBitrate(leastBitrate), gcc.SendSideBWEMaxBitrate(mostBitrate),
			gcc.SendSideBWEPacer(gcc.NewNoOpPacer()), gcc.WithLoggerFactory(quiet{}))
	})
	if err != nil {
		return err
	}
	estimate.OnNewPeerConnection(func(_ string, e cc.BandwidthEstimator) {
		e.OnTargetBitrateChange(func(bits int) {
			if c.cfg.Bitrate != nil {
				c.events.do(func() { c.cfg.Bitrate(bits) })
			}
		})
	})
	registry := &interceptor.Registry{}
	var errs []error
	for _, make := range []func() (interceptor.Factory, error){
		func() (interceptor.Factory, error) {
			return nack.NewGeneratorInterceptor(nack.WithGeneratorLoggerFactory(quiet{}))
		},
		func() (interceptor.Factory, error) {
			return nack.NewResponderInterceptor(nack.WithResponderLoggerFactory(quiet{}))
		},
		func() (interceptor.Factory, error) {
			return report.NewReceiverInterceptor(report.WithReceiverLoggerFactory(quiet{}))
		},
		func() (interceptor.Factory, error) {
			return report.NewSenderInterceptor(report.WithSenderLoggerFactory(quiet{}))
		},
		// What is added later is asked first: the numbers are written before
		// estimate sees them, and what is sent again passes by it, as it
		// drops packets of streams it does not know.
		func() (interceptor.Factory, error) { return estimate, nil },
		func() (interceptor.Factory, error) { return twcc.NewHeaderExtensionInterceptor() },
		func() (interceptor.Factory, error) { return twcc.NewSenderInterceptor(twcc.WithLoggerFactory(quiet{})) },
	} {
		f, err := make()
		errs = append(errs, err)
		if err == nil {
			registry.Add(f)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	if c.chain, err = registry.Build(""); err != nil {
		return err
	}
	c.rtcp = c.chain.BindRTCPWriter(interceptor.RTCPWriterFunc(func(packets []rtcp.Packet, _ interceptor.Attributes) (int, error) {
		c.mu.Lock()
		way := c.way
		c.mu.Unlock()
		if way == nil {
			return 0, nil
		}
		return way.writeRTCP(packets)
	}))
	c.reports = c.chain.BindRTCPReader(interceptor.RTCPReaderFunc(func(b []byte, a interceptor.Attributes) (int, interceptor.Attributes, error) {
		return copy(b, c.report), a, nil
	}))
	return nil
}

// Rotation is by how many degrees, clockwise, the picture that ends with a
// packet of video is to be turned to be upright; ok is false for one that does
// not tell.
func Rotation(p *rtp.Packet) (degrees int, ok bool) {
	b := p.GetExtension(extensionRotation)
	if len(b) != 1 {
		return 0, false
	}
	return int(b[0]&3) * 90, true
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
	ufrag, pwd, err := c.agent.GetLocalUserCredentials()
	if err != nil {
		c.setState(Failed)
		return
	}
	c.send(&setup{Ufrag: ufrag, Pwd: pwd, Fingerprints: []fingerprintOf{{Hash: "sha-256", Setup: role, Fingerprint: c.fingerprint}}})
}

// offer offers the streams, if there is something new. c.mu is held.
func (c *Conn) offer() {
	if m := c.negotiation.offer(); m != nil {
		c.send(m)
	}
}

func (c *Conn) sendCandidate(found ice.Candidate) {
	address, port := found.Address(), found.Port()
	if a, err := netip.ParseAddr(address); err == nil {
		if own, ok := c.ownAt[a.Unmap()]; ok {
			address = own.name()
			for _, b := range c.bridges {
				if b.own == own {
					port = b.to.Port
				}
			}
		}
	}
	// It is written here, as pion writes none with a name in it. The base of a
	// candidate is told to no one: of a reflector's it is of the loopback, and
	// of others an address inside the user's network.
	line := fmt.Sprintf("candidate:%s 1 udp %d %s %d typ %s", found.Foundation(), found.Priority(), address, port, found.Type())
	if found.Type() != ice.CandidateTypeHost {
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
	// The side that waits is the server; where the other leaves it open the
	// caller is the client.
	client := f.Setup == "passive" || f.Setup != "active" && c.cfg.Outgoing
	if !c.cfg.Outgoing {
		c.sendSetup("passive")
	}
	for _, found := range c.early {
		c.addCandidate(found)
	}
	c.early = nil
	c.wg.Go(func() {
		if err := c.connect(m.Ufrag, m.Pwd, client, f); err != nil {
			c.setState(Failed)
		}
	})
	return nil
}

// connect finds a way to the other side, makes the keys, and keeps the data
// channel until the end.
func (c *Conn) connect(ufrag, pwd string, client bool, theirs fingerprintOf) error {
	var conn net.Conn
	var err error
	if c.cfg.Outgoing {
		conn, err = c.agent.Dial(c.ctx, ufrag, pwd)
	} else {
		conn, err = c.agent.Accept(c.ctx, ufrag, pwd)
	}
	if err != nil {
		return err
	}
	way := newTransport(conn, c.receive, c.receiveReport)
	c.wg.Go(way.read)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrClosed
	}
	c.way = way
	c.mu.Unlock()
	if err := way.start(c.ctx, client, c.certificate, theirs.Hash, theirs.Fingerprint); err != nil {
		return err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrClosed
	}
	c.secure = true
	c.offer()
	c.wire()
	c.mu.Unlock()
	c.setState(Connected)
	c.keepData(way)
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
	_ = c.agent.AddRemoteCandidate(parsed)
}

// wire makes the ends of the streams agreed on. c.mu is held.
func (c *Conn) wire() {
	if !c.secure {
		return
	}
	for _, m := range c.negotiation.sends {
		if c.senders[m.ssrc] == nil {
			way := c.way
			c.senders[m.ssrc] = c.chain.BindLocalStream(info(m, m.ssrc), interceptor.RTPWriterFunc(func(h *rtp.Header, payload []byte, _ interceptor.Attributes) (int, error) {
				return way.writeRTP(h, payload)
			}))
		}
	}
	wanted := map[uint32]bool{}
	for _, m := range c.negotiation.takes {
		wanted[m.ssrc] = true
		if c.takes[m.ssrc] == nil {
			give := c.cfg.Audio
			if m.video {
				give = c.cfg.Video
			}
			c.takes[m.ssrc] = c.take(m, m.ssrc, give, nil)
		}
		if m.rtx != 0 {
			wanted[m.rtx] = true
			if c.takes[m.rtx] == nil {
				c.takes[m.rtx] = c.take(m, m.rtx, nil, c.takes[m.ssrc])
			}
		}
	}
	// What the other side sends no longer is let go of.
	for ssrc, s := range c.takes {
		if !wanted[ssrc] {
			delete(c.takes, ssrc)
			c.chain.UnbindRemoteStream(info(s.media, ssrc))
		}
	}
	c.tellMedia()
}

func (c *Conn) take(m media, ssrc uint32, give func(*rtp.Packet), of *taken) *taken {
	s := &taken{media: m, buf: make([]byte, 8192), give: give, of: of}
	s.reader = c.chain.BindRemoteStream(info(m, ssrc), interceptor.RTPReaderFunc(func(b []byte, a interceptor.Attributes) (int, interceptor.Attributes, error) {
		return copy(b, s.now), a, nil
	}))
	return s
}

// receive takes a packet of the other side's media. One of a stream not agreed
// on yet is dropped: there is no one to give it to.
func (c *Conn) receive(header *rtp.Header, packet []byte) {
	c.mu.Lock()
	s := c.takes[header.SSRC]
	c.mu.Unlock()
	if s != nil {
		s.receive(packet)
	}
}

func (c *Conn) receiveReport(packet []byte) {
	c.report = packet
	buf := make([]byte, len(packet))
	if _, _, err := c.reports.Read(buf, interceptor.Attributes{}); err != nil {
		return
	}
	packets, err := rtcp.Unmarshal(packet)
	if err != nil {
		return
	}
	for _, p := range packets {
		switch p.(type) {
		case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
			if c.cfg.KeyFrame != nil {
				c.events.do(c.cfg.KeyFrame)
			}
		}
	}
}

// AskKeyFrame asks the other side for a picture that needs none before it.
func (c *Conn) AskKeyFrame() {
	c.mu.Lock()
	var ask []rtcp.Packet
	for _, m := range c.negotiation.takes {
		if m.video && c.secure && !c.closed {
			ask = append(ask, &rtcp.PictureLossIndication{SenderSSRC: c.negotiation.audio.ssrc, MediaSSRC: m.ssrc})
		}
	}
	c.mu.Unlock()
	if ask != nil {
		_, _ = c.rtcp.Write(ask, interceptor.Attributes{})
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
	h := p.Header.Clone()
	h.SSRC, h.PayloadType = m.ssrc, m.payload
	_, err := s.Write(&h, p.Payload, interceptor.Attributes{})
	return err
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
	if c.data != nil {
		own := c.own
		text, data := encode(&own), c.data
		c.signals.do(func() { _, _ = data.WriteDataChannel(text, true) })
	}
}

// keepData opens the data channel, which the caller does, and reads it until
// the end. Without it the call goes on: only the states of the media are not
// told.
func (c *Conn) keepData(way *transport) {
	// Both sides start at once, as WebRTC does.
	a, err := sctp.Client(sctp.Config{NetConn: way.secure, LoggerFactory: quiet{}, MaxMessageSize: maxSignal})
	if err != nil {
		return
	}
	defer a.Close()
	config := &datachannel.Config{ChannelType: datachannel.ChannelTypeReliable, Label: "data", LoggerFactory: quiet{}}
	var d *datachannel.DataChannel
	if c.cfg.Outgoing {
		d, err = datachannel.Dial(a, 0, config)
	} else {
		d, err = datachannel.Accept(a, config)
	}
	if err != nil {
		return
	}
	c.mu.Lock()
	c.data = d
	c.tellMedia()
	c.mu.Unlock()
	buf := make([]byte, maxSignal)
	for {
		n, _, err := d.ReadDataChannel(buf)
		if err != nil {
			return
		}
		if parsed, err := parse(buf[:n]); err == nil {
			_ = c.handle(parsed)
		}
	}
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
	c.data = nil
	way := c.way
	c.mu.Unlock()
	c.stop()
	if way != nil && way.secure != nil {
		// The other side is told by DTLS too.
		_ = way.secure.Close()
	}
	if c.agent != nil {
		_ = c.agent.GracefulClose()
	}
	if c.chain != nil {
		_ = c.chain.Close()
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
