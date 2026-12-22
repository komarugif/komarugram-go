// SPDX-License-Identifier: Unlicense OR MIT

package mp4

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/testenv"
	"komarugram/pkg/program"
)

// muxed is a file of the pictures of testdata/opus.mp4 with its sound, or the
// one of testdata/tone.m4a, and what it was made of.
func muxed(t *testing.T, sound MuxCodec) ([]byte, *File, *Audio) {
	t.Helper()
	data, err := os.ReadFile("testdata/opus.mp4")
	if err != nil {
		t.Fatal(err)
	}
	pictures, err := Demux(data)
	if err != nil {
		t.Fatal(err)
	}
	video := MuxTrack{Codec: MuxH264, Config: pictures.Config, Width: pictures.Width, Height: pictures.Height, Timescale: 90000, Length: 90000}
	for i, s := range pictures.Samples {
		// Pictures of a camera do not come at one pace.
		long := uint32(8000 + i%2*2000)
		video.Samples = append(video.Samples, MuxSample{Data: s.Data, Duration: long, Keyframe: s.Keyframe})
	}
	demux, unit := DemuxOpusAt, uint32(960)
	if sound == MuxAAC {
		if data, err = os.ReadFile("testdata/tone.m4a"); err != nil {
			t.Fatal(err)
		}
		demux, unit = DemuxAudioAt, 1024
	}
	audio, err := demux(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	track := MuxTrack{Codec: sound, Config: audio.Config, Channels: audio.Channels, Timescale: audio.Timescale, Length: uint64(audio.Starts[len(audio.Units)])}
	if sound == MuxOpus {
		track.Skip = uint64(binary.LittleEndian.Uint16(audio.Config[10:]))
	}
	for i := range audio.Units {
		data, err := audio.Unit(i, nil)
		if err != nil {
			t.Fatal(err)
		}
		track.Samples = append(track.Samples, MuxSample{Data: data, Duration: unit, Keyframe: true})
	}
	var out bytes.Buffer
	if err := Mux(&out, video, track); err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), pictures, audio
}

func TestMux(t *testing.T) {
	for _, codec := range []MuxCodec{MuxAAC, MuxOpus} {
		t.Run(string(codec), func(t *testing.T) {
			data, pictures, sound := muxed(t, codec)
			got, err := Demux(data)
			if err != nil {
				t.Fatal(err)
			}
			if got.Width != pictures.Width || got.Height != pictures.Height || !bytes.Equal(got.Config, pictures.Config) || len(got.Samples) != len(pictures.Samples) {
				t.Fatalf("a video of %dx%d, %d samples", got.Width, got.Height, len(got.Samples))
			}
			for i, s := range got.Samples {
				if !bytes.Equal(s.Data, pictures.Samples[i].Data) || s.Keyframe != pictures.Samples[i].Keyframe {
					t.Fatalf("picture %d changed", i)
				}
			}
			if d := got.Duration - time.Second; d != 0 {
				t.Errorf("the video is %v long", got.Duration)
			}
			demux := DemuxAudioAt
			if codec == MuxOpus {
				demux = DemuxOpusAt
				if _, err := DemuxAudio(data); err != ErrUnsupportedAudio {
					t.Errorf("Opus taken for AAC: %v", err)
				}
			}
			audio, err := demux(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(audio.Config, sound.Config) || len(audio.Units) != len(sound.Units) {
				t.Fatalf("a sound of %d units with the configuration %q, not %q", len(audio.Units), audio.Config, sound.Config)
			}
			for i := range audio.Units {
				a, _ := audio.Unit(i, nil)
				b, _ := sound.Unit(i, nil)
				if !bytes.Equal(a, b) {
					t.Fatalf("unit %d changed", i)
				}
			}
		})
	}
}

func TestMuxPlaysInFFmpeg(t *testing.T) {
	testenv.Integration(t, "FFmpeg decodes a file")
	ff, err := program.LookPath("ffmpeg")
	if err != nil {
		t.Skip("needs FFmpeg")
	}
	for _, codec := range []MuxCodec{MuxAAC, MuxOpus} {
		data, _, _ := muxed(t, codec)
		path := filepath.Join(t.TempDir(), "muxed.mp4")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := program.Command(ff, "-hide_banner", "-v", "warning", "-xerror", "-i", path, "-fps_mode", "passthrough", "-f", "null", "-").CombinedOutput()
		if err != nil || len(out) > 0 {
			t.Errorf("%s: %v: %s", codec, err, out)
		}
	}
}
