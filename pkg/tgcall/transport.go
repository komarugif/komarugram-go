// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package tgcall

import (
	"context"
	"crypto"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/pion/dtls/v3"
	"github.com/pion/dtls/v3/pkg/crypto/fingerprint"
	"github.com/pion/dtls/v3/pkg/crypto/selfsign"
	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/srtp/v3"
	"github.com/pion/transport/v4/packetio"
)

// transport is what goes over the way ICE found: DTLS, whose handshake gives
// the keys of the media and which carries the data channel, and the media
// itself, in SRTP. All of a side's streams share it, told apart by their SSRC.
//
// pion/webrtc has transports for this too. They hold up everything for a
// stream that comes before it was agreed on, and without a whole
// PeerConnection run no interceptors: no packet lost is asked for again.
type transport struct {
	conn net.Conn
	// handshake holds the packets of DTLS until it reads them.
	handshake *packetio.Buffer
	secure    *dtls.Conn

	mu      sync.Mutex
	out, in *srtp.Context // nil before the handshake
	buf     []byte

	// media and control get each packet of RTP and RTCP, decrypted, from one
	// goroutine; the bytes are good for the call.
	media   func(header *rtp.Header, packet []byte)
	control func(packet []byte)
}

// certificate is a side's, made for one call; the other is told its
// fingerprint by signaling, which the call's key protects.
func certificate() (tls.Certificate, string, error) {
	c, err := selfsign.GenerateSelfSigned()
	if err != nil {
		return c, "", err
	}
	parsed, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return c, "", err
	}
	print, err := fingerprint.Fingerprint(parsed, crypto.SHA256)
	return c, strings.ToUpper(print), err
}

func newTransport(conn net.Conn, media func(*rtp.Header, []byte), control func([]byte)) *transport {
	return &transport{conn: conn, handshake: packetio.NewBuffer(), media: media, control: control}
}

// read gives out what comes until the way is closed.
func (t *transport) read() {
	defer t.handshake.Close()
	buf := make([]byte, 8192)
	for {
		n, err := t.conn.Read(buf)
		if err != nil {
			return
		}
		packet := buf[:n]
		// The first byte tells the protocol (RFC 7983), and the second what of
		// RTP's it is (RFC 5761).
		switch {
		case n < 12:
		case packet[0] >= 20 && packet[0] < 64:
			_, _ = t.handshake.Write(packet)
		case packet[0] >= 128 && packet[0] < 192:
			t.mu.Lock()
			in := t.in
			t.mu.Unlock()
			if in == nil {
				continue // the keys are not there yet
			}
			if packet[1] >= 192 && packet[1] < 224 {
				if plain, err := in.DecryptRTCP(nil, packet, nil); err == nil {
					t.control(plain)
				}
				continue
			}
			var header rtp.Header
			if plain, err := in.DecryptRTP(nil, packet, &header); err == nil {
				t.media(&header, plain)
			}
		}
	}
}

// ReadFrom and the rest make the transport the net.PacketConn DTLS takes.
func (t *transport) ReadFrom(p []byte) (int, net.Addr, error) {
	n, err := t.handshake.Read(p)
	return n, t.conn.RemoteAddr(), err
}
func (t *transport) WriteTo(p []byte, _ net.Addr) (int, error) { return t.conn.Write(p) }
func (t *transport) LocalAddr() net.Addr                       { return t.conn.LocalAddr() }
func (t *transport) SetReadDeadline(at time.Time) error        { return t.handshake.SetReadDeadline(at) }
func (t *transport) SetWriteDeadline(time.Time) error          { return nil }
func (t *transport) SetDeadline(at time.Time) error            { return t.SetReadDeadline(at) }
func (t *transport) Close() error                              { return t.handshake.Close() }

var errPeer = errors.New("the other side is not who signaling told")

// start makes the handshake, as its client or its server, with the side whose
// certificate has the fingerprint theirs.
func (t *transport) start(ctx context.Context, client bool, own tls.Certificate, algorithm, theirs string) error {
	hash, err := fingerprint.HashFromString(algorithm)
	if err != nil {
		return err
	}
	config := &dtls.Config{
		Certificates:           []tls.Certificate{own},
		SRTPProtectionProfiles: []dtls.SRTPProtectionProfile{dtls.SRTP_AEAD_AES_128_GCM, dtls.SRTP_AES128_CM_HMAC_SHA1_80},
		ExtendedMasterSecret:   dtls.RequireExtendedMasterSecret,
		ClientAuth:             dtls.RequireAnyClientCert,
		// The certificate is nobody's but for its fingerprint.
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errPeer
			}
			c, err := x509.ParseCertificate(raw[0])
			if err != nil {
				return err
			}
			print, err := fingerprint.Fingerprint(c, hash)
			if err != nil || subtle.ConstantTimeCompare([]byte(strings.ToLower(print)), []byte(strings.ToLower(theirs))) != 1 {
				return errPeer
			}
			return nil
		},
		LoggerFactory: quiet{},
	}
	if client {
		t.secure, err = dtls.Client(t, t.conn.RemoteAddr(), config)
	} else {
		t.secure, err = dtls.Server(t, t.conn.RemoteAddr(), config)
	}
	if err != nil {
		return err
	}
	if err := t.secure.HandshakeContext(ctx); err != nil {
		return err
	}
	state, ok := t.secure.ConnectionState()
	profile, ok2 := t.secure.SelectedSRTPProtectionProfile()
	if !ok || !ok2 {
		return errors.New("no keys for the media")
	}
	keys := &srtp.Config{Profile: map[dtls.SRTPProtectionProfile]srtp.ProtectionProfile{
		dtls.SRTP_AEAD_AES_128_GCM: srtp.ProtectionProfileAeadAes128Gcm, dtls.SRTP_AES128_CM_HMAC_SHA1_80: srtp.ProtectionProfileAes128CmHmacSha1_80,
	}[profile]}
	if err := keys.ExtractSessionKeysFromDTLS(&state, client); err != nil {
		return err
	}
	out, err := srtp.CreateContext(keys.Keys.LocalMasterKey, keys.Keys.LocalMasterSalt, keys.Profile)
	if err != nil {
		return err
	}
	in, err := srtp.CreateContext(keys.Keys.RemoteMasterKey, keys.Keys.RemoteMasterSalt, keys.Profile, srtp.SRTPReplayProtection(1024), srtp.SRTCPReplayProtection(64))
	if err != nil {
		return err
	}
	t.mu.Lock()
	t.out, t.in = out, in
	t.mu.Unlock()
	return nil
}

// writeRTP and writeRTCP encrypt a packet and send it. Before the keys are
// there it goes nowhere.
func (t *transport) writeRTP(header *rtp.Header, payload []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.out == nil {
		return len(payload), nil
	}
	size := header.MarshalSize()
	if need := size + len(payload); cap(t.buf) < need {
		t.buf = make([]byte, need, 2*need)
	}
	plain := t.buf[:size+len(payload)]
	if _, err := header.MarshalTo(plain); err != nil {
		return 0, err
	}
	copy(plain[size:], payload)
	sealed, err := t.out.EncryptRTP(nil, plain, nil)
	if err != nil {
		return 0, err
	}
	if _, err := t.conn.Write(sealed); err != nil {
		return 0, err
	}
	return len(payload), nil
}

func (t *transport) writeRTCP(packets []rtcp.Packet) (int, error) {
	plain, err := rtcp.Marshal(packets)
	if err != nil {
		return 0, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.out == nil {
		return len(plain), nil
	}
	sealed, err := t.out.EncryptRTCP(nil, plain, nil)
	if err != nil {
		return 0, err
	}
	return t.conn.Write(sealed)
}

// taken is one stream of the other side's, with what the interceptors make of
// its packets: they pull them, and are given the one that has come.
type taken struct {
	media
	now    []byte
	reader interceptor.RTPReader
	buf    []byte
	give   func(*rtp.Packet)
	// of is the stream this one sends packets of again, nil for one of its
	// own.
	of *taken
}

func (s *taken) receive(packet []byte) {
	s.now = packet
	n, _, err := s.reader.Read(s.buf, interceptor.Attributes{})
	if err != nil {
		return
	}
	p := new(rtp.Packet)
	if p.Unmarshal(append([]byte(nil), s.buf[:n]...)) != nil {
		return
	}
	if s.of == nil {
		if p.PayloadType == s.payload && s.give != nil {
			s.give(p)
		}
		return
	}
	// What is sent again has its first number before the rest (RFC 4588).
	if len(p.Payload) < 2 {
		return
	}
	first := *p
	first.SequenceNumber, first.SSRC, first.PayloadType = uint16(p.Payload[0])<<8|uint16(p.Payload[1]), s.of.ssrc, s.of.payload
	first.Payload = p.Payload[2:]
	// The number of the transport was of this packet, and is counted.
	_ = first.DelExtension(extensionTransport)
	if raw, err := first.Marshal(); err == nil {
		s.of.receive(raw)
	}
}

// info is a stream for the interceptors.
func info(m media, ssrc uint32) *interceptor.StreamInfo {
	i := &interceptor.StreamInfo{
		ID: fmt.Sprint(ssrc), Attributes: interceptor.Attributes{}, SSRC: ssrc, PayloadType: m.payload, MimeType: "audio/opus", ClockRate: 48000, Channels: 2,
		RTPHeaderExtensions: []interceptor.RTPHeaderExtension{{URI: uriTransport, ID: extensionTransport}},
		RTCPFeedback:        []interceptor.RTCPFeedback{{Type: "transport-cc"}},
	}
	if m.video {
		i.MimeType, i.ClockRate, i.Channels = "video/VP8", 90000, 0
		if ssrc == m.ssrc {
			i.SSRCRetransmission, i.PayloadTypeRetransmission = m.rtx, m.again
			i.RTCPFeedback = append(i.RTCPFeedback, interceptor.RTCPFeedback{Type: "nack"}, interceptor.RTCPFeedback{Type: "nack", Parameter: "pli"}, interceptor.RTCPFeedback{Type: "goog-remb"})
		}
	}
	return i
}
