// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"crypto/aes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"errors"

	"github.com/gotd/ige"
	"github.com/gotd/td/bin"
	mt "github.com/gotd/td/crypto"
	"github.com/gotd/td/tg/e2e"
)

// Start at Telegram's initial wrapper layer and advertise MTProto 2.0.
// Raising the advertised layer requires supporting its new constructors.
const (
	initialLayer = 46
	minimumLayer = 73  // Keep previously negotiated conversations usable.
	formatLayer  = 151 // Includes spoilers and the full composer formatting set.
	localLayer   = formatLayer
)

var errPacket = errors.New("secret chat: invalid service packet")

func randomID() int64 {
	var b [8]byte
	for {
		rand.Read(b[:])
		if n := int64(binary.LittleEndian.Uint64(b[:])); n != 0 {
			return n
		}
	}
}

// For secret chats gotd's x=0 side is the initiator in both clients.
func side(initiator bool) mt.Side {
	if initiator {
		return mt.Client
	}
	return mt.Server
}

type notification struct {
	ID   int64
	Data []byte
	Sent bool
}

func makeNotification(k mt.Key, initiator bool) (notification, error) {
	id := randomID()
	l := e2e.DecryptedMessageLayer{
		RandomBytes: make([]byte, 15), Layer: initialLayer,
		Message: &e2e.DecryptedMessageService{RandomID: id, Action: &e2e.DecryptedMessageActionNotifyLayer{Layer: localLayer}},
	}
	if initiator {
		l.OutSeqNo = 1
	} else {
		l.InSeqNo = 1
	}
	data, err := encodeLayer(k, initiator, &l)
	return notification{ID: id, Data: data}, err
}

func encodeLayer(k mt.Key, initiator bool, l *e2e.DecryptedMessageLayer) ([]byte, error) {
	rand.Read(l.RandomBytes)
	var b bin.Buffer
	b.PutInt(0)
	if err := l.Encode(&b); err != nil {
		return nil, err
	}
	binary.LittleEndian.PutUint32(b.Buf, uint32(len(b.Buf)-4))
	padding := make([]byte, 32+(-len(b.Buf)&15))
	rand.Read(padding)
	return seal(k, initiator, append(b.Buf, padding...)), nil
}

func seal(k mt.Key, initiator bool, plain []byte) []byte {
	mk := mt.MessageKey(k, plain, side(initiator))
	key, iv := mt.Keys(k, mk, side(initiator))
	block, _ := aes.NewCipher(key[:])
	packet := make([]byte, 24+len(plain))
	binary.LittleEndian.PutUint64(packet, uint64(fingerprint(k)))
	copy(packet[8:], mk[:])
	ige.EncryptBlocks(block, iv[:], packet[24:], plain)
	return packet
}

// Authenticate before parsing any TL fields. Only authenticated failures
// can stop a conversation. Unauthenticated envelopes are quarantined.
func openLayer(k mt.Key, fromInitiator bool, packet []byte) ([]byte, error) {
	if len(packet) < 40 || len(packet) > 1<<20 || (len(packet)-24)%16 != 0 || int64(binary.LittleEndian.Uint64(packet)) != fingerprint(k) {
		return nil, errPacket
	}
	mk := bin.Int128(packet[8:24])
	key, iv := mt.Keys(k, mk, side(fromInitiator))
	plain := make([]byte, len(packet)-24)
	defer clear(plain)
	ige.DecryptAES256Blocks(key[:], iv[:], plain, packet[24:])
	want := mt.MessageKey(k, plain, side(fromInitiator))
	if subtle.ConstantTimeCompare(mk[:], want[:]) != 1 {
		return nil, errPacket
	}
	n := int(binary.LittleEndian.Uint32(plain))
	if n < 4 || n%4 != 0 || n > len(plain)-4 {
		return nil, errPacket
	}
	if pad := len(plain) - 4 - n; pad < 12 || pad > 1024 {
		return nil, errPacket
	}
	return append([]byte(nil), plain[4:4+n]...), nil
}

// Inspect the authenticated sequence before decoding a possibly replaced
// message. A replay of an old slot may no longer have its original body.
func sequence(data []byte, initiator bool) (int, int, error) {
	b := bin.Buffer{Buf: data}
	if b.ConsumeID(e2e.DecryptedMessageLayerTypeID) != nil {
		return 0, 0, ErrUnsupported
	}
	random, err := b.Bytes()
	if err != nil || len(random) < 15 || len(b.Buf) < 12 {
		return 0, 0, ErrExchange
	}
	_, _ = b.Int() // layer
	in, _ := b.Int()
	out, _ := b.Int()
	if in < 0 || out < 0 || in%2 != parity(initiator) || out%2 != parity(!initiator) {
		return 0, 0, ErrExchange
	}
	return in / 2, out / 2, nil
}

func decodeLayer(data []byte, id int64) (*e2e.DecryptedMessageLayer, error) {
	b := bin.Buffer{Buf: data}
	var l e2e.DecryptedMessageLayer
	if l.Decode(&b) != nil || len(b.Buf) != 0 || l.Message == nil {
		loose, err := lenientLayer(data, id)
		if err != nil {
			return nil, err
		}
		l = *loose
	}
	if len(l.RandomBytes) < 15 || l.Layer < initialLayer || l.Message.GetRandomID() != id || id == 0 {
		return nil, ErrExchange
	}
	return &l, nil
}
