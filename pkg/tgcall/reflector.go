// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package tgcall

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/logging"
	"github.com/pion/transport/v4"
	"github.com/pion/turn/v5"
)

// A reflector is a server of Telegram's that passes packets between the two
// sides of a call, neither of which then learns the other's address. Its
// protocol is its own (tgcalls' v2/ReflectorPort.cpp), and pion knows of
// relays only TURN: so each reflector gets a TURN server here, inside the
// process and reached over the loopback, whose relayed packets go through the
// reflector. The places of a side there have names in signaling, and
// addresses of a network for benchmarks (RFC 2544) for pion, which no packet
// on the wire has.

// placeholders is the network of the addresses given to places at reflectors.
var placeholders = netip.MustParsePrefix("198.18.0.0/15")

// place is one side at a reflector: the reflector's number in the call, and
// the tag the side chose.
type place struct {
	server uint8
	tag    uint32
}

// name is how signaling calls a place.
func (p place) name() string { return fmt.Sprintf("reflector-%d-%d.reflector", p.server, p.tag) }

func parsePlace(name string) (place, bool) {
	name, ok := strings.CutPrefix(name, "reflector-")
	name, ok2 := strings.CutSuffix(name, ".reflector")
	server, tag, ok3 := strings.Cut(name, "-")
	s, err := strconv.ParseUint(server, 10, 8)
	t, err2 := strconv.ParseUint(tag, 10, 32)
	return place{uint8(s), uint32(t)}, ok && ok2 && ok3 && err == nil && err2 == nil && t != 0
}

// places gives each place its address.
type places struct {
	mu   sync.Mutex
	next netip.Addr
	addr map[place]netip.Addr
	at   map[netip.Addr]place
}

// maxPlaces bounds them: the other side can name as many as it likes.
const maxPlaces = 256

func newPlaces() *places {
	return &places{next: placeholders.Addr().Next(), addr: map[place]netip.Addr{}, at: map[netip.Addr]place{}}
}

func (p *places) address(at place) (netip.Addr, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a, ok := p.addr[at]
	if !ok {
		if len(p.addr) >= maxPlaces {
			return a, false
		}
		a = p.next
		p.next = a.Next()
		p.addr[at], p.at[a] = a, at
	}
	return a, true
}

func (p *places) place(a netip.Addr) (place, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	at, ok := p.at[a.Unmap()]
	return at, ok
}

// placePort is the port of the addresses of places; they need one.
const placePort = 9

// reflector is a side's socket at one.
type reflector struct {
	net.PacketConn
	server net.Addr
	peer   [12]byte // the part of the call's tag both sides have
	own    place
	places *places

	once  sync.Once
	ready chan struct{} // closed as the server answers
	done  chan struct{}
}

const (
	reflectorHeader = 16 + 4 + 4
	// The server is told of the side at first often, until it answers, and
	// then so that it keeps it.
	helloSoon  = 500 * time.Millisecond
	helloLater = 10 * time.Second
)

// openReflector takes the place own at a server; tag is the call's.
func openReflector(listen func() (net.PacketConn, error), s Server, own place, all *places) (*reflector, error) {
	if len(s.Tag) != 16 {
		return nil, errors.New("a reflector without its tag")
	}
	addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(s.Host, strconv.Itoa(s.Port)))
	if err != nil {
		return nil, err
	}
	conn, err := listen()
	if err != nil {
		return nil, err
	}
	r := &reflector{PacketConn: conn, server: addr, own: own, places: all, ready: make(chan struct{}), done: make(chan struct{})}
	copy(r.peer[:], s.Tag)
	go r.greet()
	return r, nil
}

// greet keeps the server knowing of this side.
func (r *reflector) greet() {
	hello := append(r.header(r.own.tag), bytes.Repeat([]byte{0xff}, 12)...)
	hello = append(hello, 0xfe, 0xff, 0xff, 0xff)
	hello = binary.BigEndian.AppendUint64(hello, 123)
	ready := r.ready
	for {
		_, _ = r.PacketConn.WriteTo(hello, r.server)
		wait := helloLater
		if ready != nil {
			wait = helloSoon
		}
		select {
		case <-ready:
			ready = nil
		case <-time.After(wait):
		case <-r.done:
			return
		}
	}
}

// header is the first 16 bytes of a packet: the call's tag with that of the
// side it is for. The tags are in the order of bytes of the machines tgcalls
// runs on.
func (r *reflector) header(to uint32) []byte {
	return binary.LittleEndian.AppendUint32(append([]byte{}, r.peer[:]...), to)
}

// WriteTo sends to a place at this reflector; what is for anywhere else goes
// nowhere, as pion pairs a relay with every address.
func (r *reflector) WriteTo(data []byte, addr net.Addr) (int, error) {
	udp, ok := addr.(*net.UDPAddr)
	if !ok {
		return len(data), nil
	}
	to, ok := r.places.place(udp.AddrPort().Addr())
	if !ok || to.server != r.own.server {
		return len(data), nil
	}
	packet := binary.LittleEndian.AppendUint32(r.header(to.tag), r.own.tag)
	packet = binary.BigEndian.AppendUint32(packet, uint32(len(data)))
	packet = append(packet, data...)
	for len(packet)%4 != 0 {
		packet = append(packet, 0)
	}
	if _, err := r.PacketConn.WriteTo(packet, r.server); err != nil {
		return 0, err
	}
	return len(data), nil
}

func (r *reflector) ReadFrom(data []byte) (int, net.Addr, error) {
	buf := make([]byte, len(data)+reflectorHeader+3)
	for {
		n, from, err := r.PacketConn.ReadFrom(buf)
		if err != nil {
			return 0, nil, err
		}
		packet := buf[:n]
		if !sameAddr(from, r.server) || n < 16 || !bytes.Equal(packet[:12], r.peer[:]) {
			continue
		}
		r.once.Do(func() { close(r.ready) })
		if n < 28 && n <= reflectorHeader || n >= 28 && bytes.Equal(packet[16:28], bytes.Repeat([]byte{0xff}, 12)) {
			continue // the server's own
		}
		size := binary.BigEndian.Uint32(packet[20:])
		if uint64(size) > uint64(n-reflectorHeader) {
			continue
		}
		a, ok := r.places.address(place{r.own.server, binary.LittleEndian.Uint32(packet[16:])})
		if !ok {
			continue
		}
		return copy(data, packet[reflectorHeader:reflectorHeader+size]), &net.UDPAddr{IP: a.AsSlice(), Port: placePort}, nil
	}
}

func sameAddr(a, b net.Addr) bool {
	x, ok := a.(*net.UDPAddr)
	y, ok2 := b.(*net.UDPAddr)
	return ok && ok2 && x.Port == y.Port && x.IP.Equal(y.IP)
}

func (r *reflector) Close() error {
	select {
	case <-r.done:
		return nil
	default:
	}
	close(r.done)
	return r.PacketConn.Close()
}

// bridge is the TURN server in front of one reflector.
type bridge struct {
	server         *turn.Server
	addr           string
	user, password string

	listen func() (net.PacketConn, error)
	to     Server
	own    place
	places *places
}

// relayWait is how long a reflector may take to answer: the place at one that
// does not is not told to the other side.
const relayWait = 5 * time.Second

func newBridge(network transport.Net, s Server, all *places) (*bridge, error) {
	secret := make([]byte, 20)
	rand.Read(secret)
	b := &bridge{user: hex.EncodeToString(secret[:8]), password: hex.EncodeToString(secret[8:]), to: s, places: all}
	b.listen = func() (net.PacketConn, error) { return network.ListenPacket("udp", ":0") }
	for b.own = (place{server: s.ID}); b.own.tag == 0; {
		var tag [4]byte
		rand.Read(tag[:])
		b.own.tag = binary.LittleEndian.Uint32(tag[:])
	}
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	b.addr = conn.LocalAddr().String()
	const realm = "komarugram"
	key := turn.GenerateAuthKey(b.user, realm, b.password)
	b.server, err = turn.NewServer(turn.ServerConfig{
		Realm: realm,
		AuthHandler: func(ra *turn.RequestAttributes) (string, []byte, bool) {
			return ra.Username, key, ra.Username == b.user
		},
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: conn, RelayAddressGenerator: b}},
		LoggerFactory:     quiet{},
	})
	if err != nil {
		conn.Close()
		return nil, err
	}
	return b, nil
}

// Validate and the Allocate methods are turn.RelayAddressGenerator.
func (b *bridge) Validate() error { return nil }

func (b *bridge) AllocatePacketConn(turn.AllocateListenerConfig) (net.PacketConn, net.Addr, error) {
	r, err := openReflector(b.listen, b.to, b.own, b.places)
	if err != nil {
		return nil, nil, err
	}
	a, ok := b.places.address(b.own)
	if !ok {
		r.Close()
		return nil, nil, errors.New("too many places")
	}
	return r, &net.UDPAddr{IP: a.AsSlice(), Port: placePort}, nil
}

func (b *bridge) AllocateListener(turn.AllocateListenerConfig) (net.Listener, net.Addr, error) {
	return nil, nil, errors.ErrUnsupported
}

func (b *bridge) AllocateConn(turn.AllocateConnConfig) (net.Conn, error) {
	return nil, errors.ErrUnsupported
}

func (b *bridge) close() { _ = b.server.Close() }

// outside is the network of the machine for pion, on which nothing is sent to
// the addresses of places: pion pairs its own sockets with them too.
type outside struct{ transport.Net }

func (o outside) ListenPacket(network, address string) (net.PacketConn, error) {
	c, err := o.Net.ListenPacket(network, address)
	if err != nil {
		return nil, err
	}
	return outsidePacket{c}, nil
}

func (o outside) ListenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error) {
	c, err := o.Net.ListenUDP(network, addr)
	if err != nil {
		return nil, err
	}
	return outsideUDP{c}, nil
}

type (
	outsidePacket struct{ net.PacketConn }
	outsideUDP    struct{ transport.UDPConn }
)

func (c outsidePacket) WriteTo(data []byte, addr net.Addr) (int, error) {
	if nowhere(addr) {
		return len(data), nil
	}
	return c.PacketConn.WriteTo(data, addr)
}

func (c outsideUDP) WriteTo(data []byte, addr net.Addr) (int, error) {
	if nowhere(addr) {
		return len(data), nil
	}
	return c.UDPConn.WriteTo(data, addr)
}

func nowhere(addr net.Addr) bool {
	udp, ok := addr.(*net.UDPAddr)
	return ok && placeholders.Contains(udp.AddrPort().Addr().Unmap())
}

// quiet makes loggers of pion that log nothing, but for KOMARUGRAM_CALL_LOG:
// what they tell has the addresses of both sides.
type quiet struct{}

func (quiet) NewLogger(scope string) logging.LeveledLogger {
	f := logging.NewDefaultLoggerFactory()
	f.DefaultLogLevel = logging.LogLevelDisabled
	if os.Getenv("KOMARUGRAM_CALL_LOG") != "" {
		f.DefaultLogLevel = logging.LogLevelDebug
	}
	return f.NewLogger(scope)
}
