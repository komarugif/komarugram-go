// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package tgcall

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"math/big"
	mathrand "math/rand/v2"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/rtp"
)

// end is one side of a call in a test.
type end struct {
	*Conn
	states chan State
	media  chan MediaState
	audio  chan *rtp.Packet
	video  chan *rtp.Packet
	bits   chan int
	peer   *end
	early  chan []byte

	mu   sync.Mutex
	told []string // the addresses it told the other side
}

// fakeReflector passes packets between the sides as Telegram's servers do.
func fakeReflector(t *testing.T, drops ...func() bool) (addr *net.UDPAddr, passed func() int) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	var mu sync.Mutex
	count := 0
	go func() {
		sides := map[string]*net.UDPAddr{}
		buf := make([]byte, 2048)
		for {
			n, from, err := c.ReadFromUDP(buf)
			if err != nil {
				return
			}
			p := buf[:n]
			if n == 40 && bytes.Equal(p[16:28], bytes.Repeat([]byte{0xff}, 12)) {
				sides[string(p[:16])] = from
				_, _ = c.WriteToUDP(p, from)
				continue
			}
			if to := sides[string(p[:16])]; to != nil {
				if len(drops) > 0 && drops[0]() {
					continue
				}
				mu.Lock()
				count++
				mu.Unlock()
				_, _ = c.WriteToUDP(p, to)
			}
		}
	}()
	return c.LocalAddr().(*net.UDPAddr), func() int { mu.Lock(); defer mu.Unlock(); return count }
}

// connect makes both sides of a call.
func connect(t *testing.T, direct bool, servers []Server) (caller, callee *end) {
	key := make([]byte, KeySize)
	rand.Read(key)
	ends := [2]*end{}
	for i := range ends {
		ends[i] = &end{states: make(chan State, 16), media: make(chan MediaState, 16), audio: make(chan *rtp.Packet, 64), video: make(chan *rtp.Packet, 1024), bits: make(chan int, 1), early: make(chan []byte, 256)}
	}
	ends[0].peer, ends[1].peer = ends[1], ends[0]
	for i, e := range ends {
		c, err := Dial(Config{
			Key: key, Outgoing: i == 0, Direct: direct, Servers: servers,
			Signal:   func(p []byte) { e.peer.early <- p },
			State:    func(s State) { e.states <- s },
			Media:    func(m MediaState) { e.media <- m },
			Audio:    func(p *rtp.Packet) { put(e.audio, p) },
			Video:    func(p *rtp.Packet) { put(e.video, p) },
			KeyFrame: func() {},
			Bitrate: func(n int) {
				select {
				case <-e.bits:
				default:
				}
				e.bits <- n
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		e.Conn = c
	}
	for _, e := range ends {
		stop, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case p := <-e.early:
					e.spy(p)
					_ = e.Receive(p)
				case <-stop:
					return
				}
			}
		}()
		t.Cleanup(func() { close(stop); <-done; e.Close() })
	}
	return ends[0], ends[1]
}

// spy notes the addresses in a packet for e.
func (e *end) spy(packet []byte) {
	c := newCrypt(e.cfg.Key, e.cfg.Outgoing)
	messages, _ := c.open(packet)
	for _, m := range messages {
		if parsed, _ := parse(m); parsed != nil {
			if c, ok := parsed.(*candidates); ok {
				e.mu.Lock()
				for _, one := range c.Candidates {
					e.told = append(e.told, strings.Fields(one.SDP)[4])
				}
				e.mu.Unlock()
			}
		}
	}
}

func put(ch chan *rtp.Packet, p *rtp.Packet) {
	select {
	case ch <- p:
	default:
	}
}

func wait[T any](t *testing.T, what string, ch <-chan T, good func(T) bool) T {
	t.Helper()
	timeout := time.After(20 * time.Second)
	for {
		select {
		case v := <-ch:
			if good(v) {
				return v
			}
		case <-timeout:
			t.Fatalf("no %s", what)
		}
	}
}

// talk sends packets from one side until the other has one.
func talk(t *testing.T, what string, write func(*rtp.Packet) error, got <-chan *rtp.Packet, payload string) {
	t.Helper()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for n := uint16(1); ; n++ {
			_ = write(&rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: n, Timestamp: uint32(n) * 960}, Payload: []byte(payload)})
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	wait(t, what, got, func(p *rtp.Packet) bool { return string(p.Payload) == payload })
}

// A tenth of the packets is lost on the way: those of pictures are asked for
// and sent again, and the sender learns how the network is.
func TestLostPicturesComeAgain(t *testing.T) {
	var losing atomic.Int32 // in percent
	addr, _ := fakeReflector(t, func() bool { return mathrand.IntN(100) < int(losing.Load()) })
	tag := make([]byte, 16)
	rand.Read(tag)
	a, b := connect(t, false, []Server{{ID: 1, Host: "127.0.0.1", Port: addr.Port, Tag: tag}})
	up := func(s State) bool { return s == Connected }
	wait(t, "connection", a.states, up)
	wait(t, "connection", b.states, up)
	a.SetMedia(MediaState{Video: VideoOn})
	talk(t, "pictures", a.WriteVideo, b.video, "\x10first")
	for len(b.video) > 0 {
		<-b.video
	}
	losing.Store(10)
	const count = 400
	got := map[uint16]bool{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for len(got) < count {
			select {
			case p := <-b.video:
				if n := p.SequenceNumber - 30000; n < count {
					got[n] = true
				}
			case <-time.After(3 * time.Second):
				return
			}
		}
	}()
	for n := range uint16(count) {
		_ = a.WriteVideo(&rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: 30000 + n, Timestamp: uint32(n/4) * 3750, Marker: n%4 == 3}, Payload: append([]byte{0x10}, make([]byte, 800)...)})
		time.Sleep(3 * time.Millisecond)
	}
	<-done
	// What is asked for again may be lost again, and is asked for once more.
	if len(got) < count*98/100 {
		t.Errorf("%d of %d packets came", len(got), count)
	}
	// Much more is lost: the pictures are to take fewer bits.
	losing.Store(35)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for n := uint16(count); ; n++ {
			_ = a.WriteVideo(&rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: 30000 + n, Timestamp: uint32(n/4) * 3750, Marker: n%4 == 3}, Payload: append([]byte{0x10}, make([]byte, 800)...)})
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	wait(t, "word of a bad network", a.bits, func(bits int) bool { return bits < StartBitrate*9/10 })
}

// The packets carry the extensions by the numbers signaling tells, by which an
// official client measures the network.
func TestExtensionsHaveTheirNumbers(t *testing.T) {
	a, b := connect(t, true, nil)
	wait(t, "connection", b.states, func(s State) bool { return s == Connected })
	b.SetMedia(MediaState{Video: VideoOn})
	for what, of := range map[string]struct {
		write func(*rtp.Packet) error
		got   chan *rtp.Packet
	}{"sound": {b.WriteAudio, a.audio}, "pictures": {b.WriteVideo, a.video}} {
		stop := make(chan struct{})
		go func() {
			for n := uint16(1); ; n++ {
				_ = of.write(&rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: n, Marker: true}, Payload: []byte("\x10x")})
				select {
				case <-stop:
					return
				case <-time.After(10 * time.Millisecond):
				}
			}
		}()
		var seen []uint16
		for len(seen) < 5 {
			p := wait(t, what, of.got, func(*rtp.Packet) bool { return true })
			var number rtp.TransportCCExtension
			if err := number.Unmarshal(p.GetExtension(extensionTransport)); err != nil {
				t.Fatalf("%s: no transport number in %v: %v", what, p.GetExtensionIDs(), err)
			}
			seen = append(seen, number.TransportSequence)
		}
		close(stop)
		if seen[4]-seen[0] < 4 || seen[4]-seen[0] > 20 {
			t.Errorf("%s: the numbers are %v", what, seen)
		}
	}
}

func call(t *testing.T, a, b *end) {
	t.Helper()
	up := func(s State) bool { return s == Connected }
	wait(t, "connection of the caller", a.states, up)
	wait(t, "connection of the callee", b.states, up)
	talk(t, "sound of the caller", a.WriteAudio, b.audio, "hello")
	talk(t, "sound of the callee", b.WriteAudio, a.audio, "hi there")
	a.SetMedia(MediaState{Muted: true})
	wait(t, "word of the caller's mute", b.media, func(m MediaState) bool { return m.Muted && m.Video == VideoOff })
	// The callee turns its camera on in the middle of the call.
	b.SetMedia(MediaState{Video: VideoOn, Rotation: 90})
	wait(t, "word of the callee's camera", a.media, func(m MediaState) bool { return m.Video == VideoOn && m.Rotation == 90 })
	talk(t, "pictures of the callee", b.WriteVideo, a.video, "\x10picture")
	a.SetMedia(MediaState{Video: VideoOn})
	talk(t, "pictures of the caller", a.WriteVideo, b.video, "\x10another")
}

func TestCallStraight(t *testing.T) {
	a, b := connect(t, true, nil)
	call(t, a, b)
}

// Without leave to connect straight, everything goes through the reflector,
// and neither side is told an address.
func TestCallThroughReflector(t *testing.T) {
	addr, passed := fakeReflector(t)
	tag := make([]byte, 16)
	rand.Read(tag)
	a, b := connect(t, false, []Server{{ID: 1, Host: "127.0.0.1", Port: addr.Port, Tag: tag}})
	call(t, a, b)
	if passed() == 0 {
		t.Error("nothing went through the reflector")
	}
	for _, e := range []*end{a, b} {
		e.mu.Lock()
		if len(e.told) == 0 {
			t.Error("no address told")
		}
		for _, addr := range e.told {
			if _, ok := parsePlace(addr); !ok {
				t.Errorf("told the address %s", addr)
			}
		}
		e.mu.Unlock()
	}
}

func TestCallWithoutFingerprintIsRefused(t *testing.T) {
	a, _ := connect(t, true, nil)
	a.mu.Lock()
	started := a.started
	a.mu.Unlock()
	if !started {
		if err := a.handle(&setup{Ufrag: "u", Pwd: "p"}); err == nil {
			t.Error("taken")
		}
	}
}

func TestPlaces(t *testing.T) {
	p, ok := parsePlace("reflector-3-4000000000.reflector")
	if !ok || p != (place{3, 4000000000}) || p.name() != "reflector-3-4000000000.reflector" {
		t.Errorf("%v %v", p, ok)
	}
	for _, bad := range []string{"", "1.2.3.4", "reflector-3-0.reflector", "reflector-300-1.reflector", "reflector-1-x.reflector", "reflector-1-2", "example.com"} {
		if _, ok := parsePlace(bad); ok {
			t.Errorf("%q is taken", bad)
		}
	}
	all := newPlaces()
	for i := range uint32(maxPlaces) {
		if _, ok := all.address(place{1, i + 1}); !ok {
			t.Fatal("too few")
		}
	}
	if _, ok := all.address(place{2, 1}); ok {
		t.Error("too many")
	}
	if _, ok := all.address(place{1, 1}); !ok {
		t.Error("a known one is refused")
	}
}

func TestSignalingPackets(t *testing.T) {
	key := make([]byte, KeySize)
	rand.Read(key)
	a, b := newCrypt(key, true), newCrypt(key, false)
	packet := a.seal([]byte("one"))
	got, err := b.open(packet)
	if err != nil || len(got) != 1 || string(got[0]) != "one" {
		t.Fatalf("%q %v", got, err)
	}
	// Sent again, it is acknowledged again, and has nothing new.
	if got, err := b.open(packet); err != nil || len(got) != 0 {
		t.Errorf("again: %q %v", got, err)
	}
	if acks := b.sealAcks(); acks == nil {
		t.Error("no ack")
	} else if got, err := a.open(acks); err != nil || len(got) != 0 {
		t.Errorf("acks: %q %v", got, err)
	}
	if b.sealAcks() != nil {
		t.Error("acks of nothing")
	}
	if _, err := a.open(packet); err == nil {
		t.Error("its own packet is taken")
	}
	for i := range packet {
		bad := bytes.Clone(packet)
		bad[i] ^= 1
		if _, err := newCrypt(key, false).open(bad); err == nil {
			t.Fatalf("changed at %d, it is taken", i)
		}
	}
	// A message's length that is not true.
	body := append(binary.BigEndian.AppendUint32(nil, 9), recordMessage, 0xff, 0xff, 0xff, 0xff, 1)
	if _, err := b.open(a.sealBody(body)); err == nil {
		t.Error("a message longer than its packet is taken")
	}
}

func TestBothOfferAtOnce(t *testing.T) {
	a, b := newNegotiation(true), newNegotiation(false)
	b.setVideo(true)
	fromA, fromB := a.offer(), b.offer()
	if a.receive(fromB) != nil {
		t.Error("the caller gives way")
	}
	answer := b.receive(fromA)
	if answer == nil {
		t.Fatal("the callee does not give way")
	}
	a.receive(answer)
	again := b.offer()
	if again == nil {
		t.Fatal("the callee does not offer again")
	}
	b.receive(a.receive(again))
	if len(a.sends) != 1 || len(a.takes) != 2 || len(b.sends) != 2 || len(b.takes) != 1 {
		t.Errorf("a sends %v and takes %v, b sends %v and takes %v", a.sends, a.takes, b.sends, b.takes)
	}
	if a.takes[1].ssrc != b.video.ssrc || a.takes[1].rtx != b.video.rtx || a.takes[1].payload != payloadVP8 {
		t.Errorf("the video is %+v, not %+v", a.takes[1], b.video)
	}
}

// An offer as tgcalls writes one, with the other codecs of its engine.
func TestOfferOfTgcalls(t *testing.T) {
	m, err := parse([]byte(`{"@type":"NegotiateChannels","exchangeId":"77","contents":[
		{"type":"audio","ssrc":"1001","payloadTypes":[{"id":111,"name":"opus","clockrate":48000,"channels":2,"feedbackTypes":[{"type":"transport-cc","subtype":""}],"parameters":{"minptime":"10"}}],"rtpExtensions":[{"id":2,"uri":"http://www.webrtc.org/experiments/rtp-hdrext/abs-send-time"}]},
		{"type":"video","ssrc":2002,"ssrcGroups":[{"semantics":"FID","ssrcs":["2002","2003"]}],"payloadTypes":[{"id":96,"name":"H264","clockrate":90000,"channels":0},{"id":120,"name":"VP8","clockrate":90000,"channels":0},{"id":121,"name":"rtx","clockrate":90000,"channels":0,"parameters":{"apt":"120"}},{"id":97,"name":"rtx","clockrate":90000,"channels":0,"parameters":{"apt":"96"}}],"rtpExtensions":[]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	n := newNegotiation(true)
	answer := n.receive(m.(*channels))
	if answer == nil || answer.Exchange != 77 || len(answer.Contents) != 2 {
		t.Fatalf("%+v", answer)
	}
	if v := answer.Contents[1]; v.SSRC != 2002 || len(v.PayloadTypes) != 2 || v.PayloadTypes[0].ID != 120 || v.PayloadTypes[1].ID != 121 {
		t.Errorf("%+v", v)
	}
	if n.takes[1] != (media{video: true, ssrc: 2002, rtx: 2003, payload: 120, again: 121}) {
		t.Errorf("%+v", n.takes[1])
	}
}

func TestKeyExchange(t *testing.T) {
	// Telegram's prime, with its generator 3.
	prime, _ := new(big.Int).SetString("C71CAEB9C6B1C9048E6C522F70F13F73980D40238E3E21C14934D037563D930F48198A0AA7C14058229493D22530F4DBFA336F6E0AC925139543AED44CCE7C3720FD51F69458705AC68CD4FE6B6B13ABDC9746512969328454F18FAF8C595F642477FE96BB2A941D5BCD1D4AC8CC49880708FA9B378E3C4F3A9060BEE67CF9A4A4A695811051907E162753B56B0F6B410DBA74D8A84B2A14B3144E0EF1284754FD17ED950D5965B4B9DD46582DB1178D169C6BC465B0D6FF9CA3928FEF5B9AE4E418FC15E83EBEA0F87FA9FF5EED70050DED2849F47BF959D956850CE929851F0D8115F635B105EE2E4E15D04B2454BF6F4FADF034B10403119CD8E3B92FCC5B", 16)
	a, err := NewExchange(3, prime.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewExchange(3, prime.Bytes(), make([]byte, KeySize))
	if err != nil {
		t.Fatal(err)
	}
	k1, f1, err1 := a.Key(b.Public)
	k2, f2, err2 := b.Key(a.Public)
	if err1 != nil || err2 != nil || !bytes.Equal(k1, k2) || f1 != f2 || len(k1) != KeySize {
		t.Errorf("%v %v, %x and %x", err1, err2, f1, f2)
	}
	if Emoji(k1, a.Public) != Emoji(k2, a.Public) {
		t.Error("the emoji differ")
	}
	for _, bad := range [][]byte{nil, {1}, prime.Bytes(), make([]byte, 300)} {
		if _, _, err := a.Key(bad); err == nil {
			t.Errorf("%x is taken", bad)
		}
	}
	if n := len(strings.Fields(emoji)); n != 333 {
		t.Errorf("%d emoji", n)
	}
}
