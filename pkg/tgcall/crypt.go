// SPDX-License-Identifier: Unlicense OR MIT

package tgcall

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
)

// KeySize is the length of a call's key, and of the public values it is made
// of.
const KeySize = 256

// What a packet of signaling is made of: its number, with two flags, then
// records of a type each (tgcalls' EncryptedConnection).
const (
	recordMessage = 0x7f
	recordAck     = 0xff
	recordEmpty   = 0xfe

	flagSingle   = 1 << 31
	flagNeedsAck = 1 << 30
	counterMask  = flagNeedsAck - 1
)

// maxSignal is the longest packet of signaling taken: 16 KiB is as long as
// tgcalls makes them, and it takes 128.
const maxSignal = 128 << 10

// keptCounters is how many numbers of packets are remembered, to take none
// twice, as tgcalls remembers them.
const keptCounters = 64

// crypt seals and opens the packets of signaling, of the version 2 of its
// protocol. Both directions have keys of their own, derived from the call's.
type crypt struct {
	key      []byte
	outgoing bool

	mu  sync.Mutex
	seq uint32
	// seen are the numbers of the latest packets taken, and floor the largest
	// forgotten: a packet no later than it is not taken.
	seen  map[uint32]bool
	floor uint32
	acks  []uint32
}

func newCrypt(key []byte, outgoing bool) *crypt {
	return &crypt{key: key, outgoing: outgoing, seen: map[uint32]bool{}}
}

// seal makes the packet of one message.
func (c *crypt) seal(message []byte) []byte {
	c.mu.Lock()
	c.seq++
	seq := c.seq
	c.mu.Unlock()
	body := binary.BigEndian.AppendUint32(nil, seq|flagNeedsAck)
	body = append(body, recordMessage)
	body = binary.BigEndian.AppendUint32(body, uint32(len(message)))
	return c.sealBody(append(body, message...))
}

// sealAcks makes the packet that tells what was received since the last, or
// nil for nothing.
func (c *crypt) sealAcks() []byte {
	c.mu.Lock()
	acks := c.acks
	c.acks = nil
	if len(acks) == 0 {
		c.mu.Unlock()
		return nil
	}
	c.seq++
	seq := c.seq
	c.mu.Unlock()
	body := append(binary.BigEndian.AppendUint32(nil, seq), recordEmpty)
	for _, a := range acks {
		body = append(binary.BigEndian.AppendUint32(body, a), recordAck)
	}
	return c.sealBody(body)
}

var errSignal = errors.New("broken signaling packet")

// open returns the messages of a packet. One sent again, as its ack was lost,
// is acknowledged again and has none.
func (c *crypt) open(packet []byte) ([][]byte, error) {
	if len(packet) < 21 || len(packet) > maxSignal {
		return nil, fmt.Errorf("%w: %d bytes", errSignal, len(packet))
	}
	x := c.offset(!c.outgoing)
	body := make([]byte, len(packet)-16)
	c.stream(packet[:16], x).XORKeyStream(body, packet[16:])
	if subtle.ConstantTimeCompare(c.messageKey(body, x), packet[:16]) != 1 {
		return nil, fmt.Errorf("%w: not of this call", errSignal)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var messages [][]byte
	for first := true; len(body) > 0; first = false {
		if len(body) < 5 {
			return messages, errSignal
		}
		seq, kind := binary.BigEndian.Uint32(body), body[4]
		body = body[5:]
		// The first record's number is the packet's.
		fresh := kind == recordAck || c.fresh(seq&counterMask)
		if first && kind != recordMessage && !fresh {
			return nil, nil
		}
		switch kind {
		case recordAck, recordEmpty:
		case recordMessage:
			if len(body) < 4 || uint64(binary.BigEndian.Uint32(body)) > uint64(len(body)-4) {
				return messages, errSignal
			}
			n := binary.BigEndian.Uint32(body)
			if fresh {
				messages = append(messages, body[4:4+n:4+n])
			}
			body = body[4+n:]
			if seq&flagNeedsAck != 0 {
				c.acks = append(c.acks, seq)
			}
		default:
			return messages, fmt.Errorf("%w: a record of type %#x", errSignal, kind)
		}
		if seq&flagSingle != 0 && len(body) > 0 {
			return messages, errSignal
		}
	}
	return messages, nil
}

// fresh reports whether a packet of that number was not taken yet, and takes
// it. c.mu is held.
func (c *crypt) fresh(counter uint32) bool {
	if counter <= c.floor || c.seen[counter] {
		return false
	}
	c.seen[counter] = true
	for len(c.seen) > keptCounters {
		low := counter
		for s := range c.seen {
			low = min(low, s)
		}
		delete(c.seen, low)
		c.floor = low
	}
	return true
}

func (c *crypt) sealBody(body []byte) []byte {
	x := c.offset(c.outgoing)
	packet := make([]byte, 16+len(body))
	copy(packet, c.messageKey(body, x))
	c.stream(packet[:16], x).XORKeyStream(packet[16:], body)
	return packet
}

// offset is where in the call's key the one of a direction starts: that of
// the packets of the caller, or of the other.
func (c *crypt) offset(caller bool) int {
	if caller {
		return 128
	}
	return 128 + 8
}

func (c *crypt) messageKey(body []byte, x int) []byte {
	h := sha256.New()
	h.Write(c.key[88+x : 88+x+32])
	h.Write(body)
	return h.Sum(nil)[8:24]
}

func (c *crypt) stream(messageKey []byte, x int) cipher.Stream {
	sum := func(parts ...[]byte) []byte {
		h := sha256.New()
		for _, p := range parts {
			h.Write(p)
		}
		return h.Sum(nil)
	}
	a := sum(messageKey, c.key[x:x+36])
	b := sum(c.key[40+x:40+x+36], messageKey)
	key := append(append(append([]byte{}, a[:8]...), b[8:24]...), a[24:32]...)
	iv := append(append(append([]byte{}, b[:4]...), a[8:16]...), b[24:28]...)
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err) // the key is of 32 bytes
	}
	return cipher.NewCTR(block, iv)
}
