// SPDX-License-Identifier: Unlicense OR MIT

package roundvideo

import (
	"testing"
	"time"

	"komarugram/pkg/mediacodec"
)

func TestPictureTrackLastsAsTheSound(t *testing.T) {
	config := []byte{0, 0, 0, 1, 0x67, 0x42, 0xc0, 0x1e, 1, 0, 0, 0, 1, 0x68, 0xce, 0x3c, 0x80}
	ms := time.Millisecond
	var packets []mediacodec.Packet
	for _, at := range []time.Duration{20 * ms, 53 * ms, 500 * ms, 990 * ms, 1100 * ms} {
		packets = append(packets, mediacodec.Packet{Data: []byte{0, 0, 1, 0x65, 0x88}, At: at, Key: at == 20*ms})
	}
	track, err := pictureTrack(packets, config, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var total uint64
	for _, s := range track.Samples {
		total += uint64(s.Duration)
	}
	if len(track.Samples) != 4 || total != 90000 || track.Length != total || track.Samples[0].Duration != 53*90 {
		t.Errorf("%d pictures, %d of %d ticks, the first for %d", len(track.Samples), total, track.Length, track.Samples[0].Duration)
	}
}
