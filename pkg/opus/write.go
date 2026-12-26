// SPDX-License-Identifier: Unlicense OR MIT

package opus

import (
	"encoding/binary"
	"errors"
	"io"
)

// Head is the OpusHead packet of a stream of channels, encoded from a sound of
// rate, whose decoder puts out preSkip samples before it starts.
func Head(channels, preSkip int, rate uint32) []byte {
	head := append([]byte("OpusHead"), 1, byte(channels))
	head = binary.LittleEndian.AppendUint16(head, uint16(preSkip))
	head = binary.LittleEndian.AppendUint32(head, rate)
	return append(head, 0, 0, 0)
}

// WriteOGG writes packets, the Opus stream that head, its OpusHead, starts, as
// an OGG file (RFC 7845). It plays length samples, at 48 kHz: what the last
// packet has more is the encoder's padding.
func WriteOGG(w io.Writer, head []byte, packets [][]byte, length int64) error {
	var s Stream
	if err := s.head(head); err != nil {
		return err
	}
	if len(packets) == 0 || length <= 0 {
		return errors.New("opus: no sound")
	}
	tags := []byte("OpusTags\x0a\x00\x00\x00KomaruGram\x00\x00\x00\x00")
	o := oggWriter{w: w}
	if err := errors.Join(o.page([][]byte{head}, 0, 2), o.page([][]byte{tags}, 0, 0)); err != nil {
		return err
	}
	// A page a second, which is what a player can move to.
	const perPage = Rate
	var at, start int64
	from, lacing := 0, 0
	for i, p := range packets {
		n := len(p)/255 + 1
		if n > 255 {
			return errors.New("opus: a packet is too large")
		}
		if i > from && (at-start >= perPage || lacing+n > 255) {
			if err := o.page(packets[from:i], at, 0); err != nil {
				return err
			}
			from, start, lacing = i, at, 0
		}
		at += int64(samples(p))
		lacing += n
	}
	return o.page(packets[from:], min(at, length+s.preSkip), 4)
}

type oggWriter struct {
	w        io.Writer
	sequence uint32
}

// page writes packets as a page that ends at sample granule. flags are 2 for
// the stream's first page and 4 for its last.
func (o *oggWriter) page(packets [][]byte, granule int64, flags byte) error {
	page := append([]byte("OggS\x00"), flags)
	page = binary.LittleEndian.AppendUint64(page, uint64(granule))
	// The one stream of the file is number 1; the checksum comes last.
	page = binary.LittleEndian.AppendUint32(page, 1)
	page = binary.LittleEndian.AppendUint32(page, o.sequence)
	page = append(page, 0, 0, 0, 0, 0)
	o.sequence++
	for _, p := range packets {
		n := len(p)
		for ; n >= 255; n -= 255 {
			page = append(page, 255)
		}
		page = append(page, byte(n))
	}
	page[26] = byte(len(page) - 27)
	for _, p := range packets {
		page = append(page, p...)
	}
	binary.LittleEndian.PutUint32(page[22:], oggChecksum(page))
	_, err := o.w.Write(page)
	return err
}

var oggTable = func() (table [256]uint32) {
	for i := range table {
		c := uint32(i) << 24
		for range 8 {
			if c&(1<<31) != 0 {
				c = c<<1 ^ 0x04c11db7
			} else {
				c <<= 1
			}
		}
		table[i] = c
	}
	return table
}()

func oggChecksum(page []byte) uint32 {
	var c uint32
	for _, b := range page {
		c = c<<8 ^ oggTable[byte(c>>24)^b]
	}
	return c
}
