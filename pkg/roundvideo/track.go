// SPDX-License-Identifier: Unlicense OR MIT

package roundvideo

import (
	"time"

	"komarugram/pkg/mediacodec"
	"komarugram/pkg/mp4"
)

// pictureTrack is the track of the pictures an encoder made, of a video as
// long as length: the first shows from the start, and the last to the end.
func pictureTrack(packets []mediacodec.Packet, config []byte, length time.Duration) (mp4.MuxTrack, error) {
	const scale = 90000
	record, err := mp4.AVCConfig(config)
	if err != nil {
		return mp4.MuxTrack{}, err
	}
	ticks := func(d time.Duration) uint64 { return uint64(d * scale / time.Second) }
	t := mp4.MuxTrack{Codec: mp4.MuxH264, Config: record, Width: Side, Height: Side, Timescale: scale}
	for i, p := range packets {
		if i > 0 && p.At >= length {
			// Taken after the last of the sound.
			break
		}
		end := length
		if i+1 < len(packets) {
			end = min(end, packets[i+1].At)
		}
		long := uint64(1)
		if e := ticks(end); e > t.Length {
			long = e - t.Length
		}
		t.Samples = append(t.Samples, mp4.MuxSample{Data: mp4.AVCSample(p.Data), Duration: uint32(long), Keyframe: p.Key})
		t.Length += long
	}
	return t, nil
}
