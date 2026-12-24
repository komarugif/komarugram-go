// SPDX-License-Identifier: Unlicense OR MIT

package mp4

import (
	"encoding/binary"
	"errors"
)

// nalUnits calls each for the NAL units of an H.264 bitstream (Annex B), which
// lie after start codes.
func nalUnits(stream []byte, each func(unit []byte)) {
	start := -1
	for i := 0; i+3 <= len(stream); i++ {
		if stream[i] != 0 || stream[i+1] != 0 || stream[i+2] != 1 {
			continue
		}
		if start >= 0 {
			each(trimZeros(stream[start:i]))
		}
		start = i + 3
		i += 2
	}
	if start >= 0 {
		each(trimZeros(stream[start:]))
	}
}

// trimZeros cuts the zeros after a unit, which are no part of it: a unit ends
// in a bit that is set.
func trimZeros(unit []byte) []byte {
	for len(unit) > 0 && unit[len(unit)-1] == 0 {
		unit = unit[:len(unit)-1]
	}
	return unit
}

// AVCConfig is the avcC record, for MuxH264, of the parameter sets in an H.264
// bitstream, as encoders put them out.
func AVCConfig(stream []byte) ([]byte, error) {
	var sps, pps [][]byte
	nalUnits(stream, func(unit []byte) {
		if len(unit) == 0 || len(unit) > 1<<16-1 {
			return
		}
		switch kind := unit[0] & 0x1f; {
		case kind == 7 && len(unit) >= 4:
			sps = append(sps, unit)
		case kind == 8:
			pps = append(pps, unit)
		}
	})
	if len(sps) == 0 || len(pps) == 0 || len(sps) > 31 || len(pps) > 255 {
		return nil, errors.New("mp4: no parameter sets of H.264")
	}
	profile := sps[0][1]
	// Lengths of 4 bytes come before the units.
	record := []byte{1, profile, sps[0][2], sps[0][3], 0xff, 0xe0 | byte(len(sps))}
	add := func(units [][]byte) {
		for _, u := range units {
			record = binary.BigEndian.AppendUint16(record, uint16(len(u)))
			record = append(record, u...)
		}
	}
	add(sps)
	record = append(record, byte(len(pps)))
	add(pps)
	if profile == 100 || profile == 110 || profile == 122 || profile == 144 {
		// 4:2:0 in 8 bits, and no extensions of the parameter sets.
		record = append(record, 0xfc|1, 0xf8, 0xf8, 0)
	}
	return record, nil
}

// AVCSample is a picture of an H.264 bitstream as a sample of MuxH264: its
// units after their lengths, without the parameter sets, which AVCConfig has.
func AVCSample(stream []byte) []byte {
	out := make([]byte, 0, len(stream)+8)
	nalUnits(stream, func(unit []byte) {
		if len(unit) == 0 {
			return
		}
		switch unit[0] & 0x1f {
		case 7, 8, 9:
			// The sets, and the mark between pictures.
			return
		}
		out = binary.BigEndian.AppendUint32(out, uint32(len(unit)))
		out = append(out, unit...)
	})
	return out
}
