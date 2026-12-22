// SPDX-License-Identifier: Unlicense OR MIT

package mp4

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"time"
)

// MuxCodec is the codec of a track that Mux writes, by its sample entry.
type MuxCodec string

const (
	// MuxH264 has the avcC record for its configuration.
	MuxH264 MuxCodec = "avc1"
	// MuxVP9 is VP9 of 8 bits a sample, 4:2:0; its configuration, the
	// profile and the level, is a byte each.
	MuxVP9 MuxCodec = "vp09"
	// MuxAAC has the AudioSpecificConfig.
	MuxAAC MuxCodec = "mp4a"
	// MuxOpus has the OpusHead packet of an OGG file.
	MuxOpus MuxCodec = "Opus"
)

// MuxTrack is a track for Mux.
type MuxTrack struct {
	Codec  MuxCodec
	Config []byte
	// Width and Height are of a video, Channels of a sound.
	Width, Height int
	Channels      int
	// Timescale is how many units of the track's time are in a second: of a
	// sound, its rate.
	Timescale uint32
	Samples   []MuxSample
	// Skip is how much of the start, in units of the track's time, is not to
	// be played, an encoder's delay; Length how much is after that.
	Skip, Length uint64
}

// MuxSample is a sample of a track, in the order it is decoded and shown.
type MuxSample struct {
	Data     []byte
	Duration uint32
	Keyframe bool
}

func (t *MuxTrack) video() bool { return t.Codec == MuxH264 || t.Codec == MuxVP9 }

// muxChunk is how much of a track lies together in the file.
const muxChunk = 500 * time.Millisecond

const movieScale = 1000

// Mux writes an MP4 file of tracks, the movie box first, so that it plays as
// it downloads.
func Mux(w io.Writer, tracks ...MuxTrack) error {
	ftyp := atom("ftyp", []byte("isom"), be32(0x200), []byte("isomiso2mp41"))
	// The chunks of the tracks, in the order of their time.
	type chunk struct {
		track, from, to int
	}
	var chunks []chunk
	at := make([]int, len(tracks))
	times := make([]time.Duration, len(tracks))
	for i, t := range tracks {
		if len(t.Samples) == 0 || t.Timescale == 0 {
			return fmt.Errorf("mp4: track %d is empty", i)
		}
	}
	for {
		next := -1
		for i, t := range tracks {
			if at[i] < len(t.Samples) && (next < 0 || times[i] < times[next]) {
				next = i
			}
		}
		if next < 0 {
			break
		}
		t, c := tracks[next], chunk{track: next, from: at[next]}
		for until := times[next] + muxChunk; at[next] < len(t.Samples) && times[next] < until; at[next]++ {
			times[next] += time.Duration(t.Samples[at[next]].Duration) * time.Second / time.Duration(t.Timescale)
		}
		if at[next] == c.from {
			return errors.New("mp4: a time is too long")
		}
		c.to = at[next]
		chunks = append(chunks, c)
	}

	// The offsets do not change how long the movie box is.
	var size int64
	moov := func(start int64) ([]byte, error) {
		offsets := make([][]uint32, len(tracks))
		counts := make([][]int, len(tracks))
		size = 0
		for _, c := range chunks {
			offsets[c.track] = append(offsets[c.track], uint32(start+size))
			counts[c.track] = append(counts[c.track], c.to-c.from)
			for _, s := range tracks[c.track].Samples[c.from:c.to] {
				size += int64(len(s.Data))
			}
		}
		if start+size > math.MaxUint32 {
			return nil, errors.New("mp4: the file is too large")
		}
		var body [][]byte
		var length uint64
		for i := range tracks {
			trak, err := tracks[i].box(i+1, offsets[i], counts[i])
			if err != nil {
				return nil, err
			}
			body = append(body, trak)
			length = max(length, tracks[i].Length*movieScale/uint64(tracks[i].Timescale))
		}
		mvhd := fullAtom("mvhd", 0, 0, be32(0, 0, movieScale, uint32(length), 0x10000), be16(0x100, 0), be32(0, 0), matrix, make([]byte, 24), be32(uint32(len(tracks)+1)))
		return atom("moov", append([][]byte{mvhd}, body...)...), nil
	}
	head, err := moov(0)
	if err != nil {
		return err
	}
	if head, err = moov(int64(len(ftyp) + len(head) + 8)); err != nil {
		return err
	}
	for _, b := range [][]byte{ftyp, head, be32(uint32(size + 8)), []byte("mdat")} {
		if _, err := w.Write(b); err != nil {
			return err
		}
	}
	for _, c := range chunks {
		for _, s := range tracks[c.track].Samples[c.from:c.to] {
			if _, err := w.Write(s.Data); err != nil {
				return err
			}
		}
	}
	return nil
}

var matrix = be32(0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000)

// box is the trak box of t, whose chunks of counts samples are at offsets.
func (t *MuxTrack) box(id int, offsets []uint32, counts []int) ([]byte, error) {
	entry, err := t.entry()
	if err != nil {
		return nil, err
	}
	var total uint64
	var sizes, stts, keys, stsc []uint32
	for i, s := range t.Samples {
		total += uint64(s.Duration)
		sizes = append(sizes, uint32(len(s.Data)))
		if n := len(stts); n > 0 && stts[n-1] == s.Duration {
			stts[n-2]++
		} else {
			stts = append(stts, 1, s.Duration)
		}
		if s.Keyframe {
			keys = append(keys, uint32(i+1))
		}
	}
	for i, n := range counts {
		if i == 0 || counts[i-1] != n {
			stsc = append(stsc, uint32(i+1), uint32(n), 1)
		}
	}
	if total > math.MaxUint32 {
		return nil, errors.New("mp4: a track is too long")
	}
	volume, media, handler := uint16(0x100), fullAtom("smhd", 0, 0, be32(0)), "soun"
	if t.video() {
		volume, media, handler = 0, fullAtom("vmhd", 0, 1, make([]byte, 8)), "vide"
	}
	stbl := [][]byte{
		fullAtom("stsd", 0, 0, be32(1), entry),
		fullAtom("stts", 0, 0, be32(uint32(len(stts)/2)), be32(stts...)),
	}
	if t.video() {
		stbl = append(stbl, fullAtom("stss", 0, 0, be32(uint32(len(keys))), be32(keys...)))
	}
	stbl = append(stbl,
		fullAtom("stsc", 0, 0, be32(uint32(len(stsc)/3)), be32(stsc...)),
		fullAtom("stsz", 0, 0, be32(0, uint32(len(sizes))), be32(sizes...)),
		fullAtom("stco", 0, 0, be32(uint32(len(offsets))), be32(offsets...)),
	)
	length := uint32(t.Length * movieScale / uint64(t.Timescale))
	return atom("trak",
		fullAtom("tkhd", 0, 3, be32(0, 0, uint32(id), 0, length, 0, 0), be16(0, 0, volume, 0), matrix, be32(uint32(t.Width)<<16, uint32(t.Height)<<16)),
		atom("edts", fullAtom("elst", 0, 0, be32(1, length, uint32(t.Skip), 0x10000))),
		atom("mdia",
			fullAtom("mdhd", 0, 0, be32(0, 0, t.Timescale, uint32(total)), be16(0x55c4, 0)),
			fullAtom("hdlr", 0, 0, be32(0), []byte(handler), make([]byte, 13)),
			atom("minf",
				media,
				atom("dinf", fullAtom("dref", 0, 0, be32(1), fullAtom("url ", 0, 1))),
				atom("stbl", stbl...),
			),
		),
	), nil
}

// entry is the sample entry of t, with the configuration of its decoder.
func (t *MuxTrack) entry() ([]byte, error) {
	head := []byte{0, 0, 0, 0, 0, 0, 0, 1}
	c := t.Config
	if t.video() {
		var config []byte
		if t.Codec == MuxH264 {
			if len(c) < 7 || c[0] != 1 {
				return nil, errors.New("mp4: no avcC for H.264")
			}
			config = atom("avcC", c)
		} else {
			if len(c) != 2 {
				return nil, errors.New("mp4: no profile and level for VP9")
			}
			// 8 bits, 4:2:0 with the chroma beside the luma, limited range,
			// the colours not told: the stream tells them.
			config = fullAtom("vpcC", 1, 0, []byte{c[0], c[1], 8<<4 | 1<<1, 2, 2, 2, 0, 0})
		}
		return atom(string(t.Codec), head, make([]byte, 16), be16(uint16(t.Width), uint16(t.Height)),
			be32(72<<16, 72<<16, 0), be16(1), make([]byte, 32), be16(24, 0xffff), config), nil
	}
	var config []byte
	switch t.Codec {
	case MuxAAC:
		if len(c) == 0 || len(c) > 64 {
			return nil, errors.New("mp4: no AudioSpecificConfig")
		}
		n := byte(len(c))
		decoder := append([]byte{4, 15 + n, 0x40, 0x15, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 5, n}, c...)
		config = fullAtom("esds", 0, 0, []byte{3, byte(len(decoder)) + 6, 0, 0, 0}, decoder, []byte{6, 1, 2})
	case MuxOpus:
		if len(c) < 19 || !bytes.HasPrefix(c, []byte("OpusHead")) || c[18] != 0 {
			return nil, errors.New("mp4: no OpusHead of one stream")
		}
		config = atom("dOps", []byte{0, c[9]}, be16(binary.LittleEndian.Uint16(c[10:])), be32(binary.LittleEndian.Uint32(c[12:])), be16(binary.LittleEndian.Uint16(c[16:])), []byte{0})
	default:
		return nil, fmt.Errorf("mp4: codec %q", t.Codec)
	}
	return atom(string(t.Codec), head, make([]byte, 8), be16(uint16(t.Channels), 16), be32(0, t.Timescale<<16), config), nil
}

func atom(kind string, parts ...[]byte) []byte {
	size := 8
	for _, p := range parts {
		size += len(p)
	}
	out := append(be32(uint32(size)), kind...)
	return append(out, bytes.Join(parts, nil)...)
}

func fullAtom(kind string, version byte, flags uint32, parts ...[]byte) []byte {
	return atom(kind, append([][]byte{be32(uint32(version)<<24 | flags)}, parts...)...)
}

func be32(values ...uint32) []byte {
	var out []byte
	for _, v := range values {
		out = binary.BigEndian.AppendUint32(out, v)
	}
	return out
}

func be16(values ...uint16) []byte {
	var out []byte
	for _, v := range values {
		out = binary.BigEndian.AppendUint16(out, v)
	}
	return out
}
