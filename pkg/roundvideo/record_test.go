// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js && (!android || !cgo)

package roundvideo

import (
	"bytes"
	"context"
	"image/jpeg"
	"os"
	"testing"
	"time"

	"komarugram/internal/testenv"
	"komarugram/pkg/video"
)

func TestDeviceLists(t *testing.T) {
	for _, tc := range []struct {
		mac  bool
		list string
	}{
		{true, "[AVFoundation @ abc] [0] FaceTime\n[AVFoundation @ abc] [1] Capture screen 0\n[AVFoundation @ abc] AVFoundation audio devices:\n[AVFoundation @ abc] [0] Mic"},
		{false, "[dshow @ abc] \"Webcam\" (video)\n[dshow @ abc] \"Mic\" (audio)"},
	} {
		cams, err := parseDevices(tc.list, tc.mac)
		if err != nil || len(cams) != 1 {
			t.Fatalf("%v %v", cams, err)
		}
	}
}

func captureFFmpeg(t *testing.T) string {
	t.Helper()
	testenv.Integration(t, "FFmpeg video and audio capture")
	ff := video.ResolveFFmpeg("")
	if ff == "" || video.ResolveFFprobe(ff) == "" || !video.HasEncoder(ff, "libx264") {
		t.Skip("needs FFmpeg with libx264 and ffprobe")
	}
	return ff
}

func TestPreviewKeepsUpWithRecording(t *testing.T) {
	ff := captureFFmpeg(t)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	// Model a single DirectShow input whose camera starts 18 frames
	// after the mic. Give FFmpeg enough cores to queue the duplicates.
	input := []string{
		"-cpucount", "24", "-re", "-f", "lavfi", "-i",
		"testsrc2=size=640x480:rate=15,setpts=PTS+18[out0];sine=frequency=440[out1]",
	}
	cam := camera{inputs: [][]string{input}, audio: "0:a"}
	commands := make(chan Command, 1)
	var stopped time.Duration
	res, err := record(ctx, ff, []camera{cam}, commands, func(f Frame) {
		if stopped == 0 && f.Duration >= 2*time.Second {
			stopped = f.Duration
			commands <- Finish
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(res.Path)
	// Compare media times, allowing for the fps filter and FFmpeg
	// polling stdin for the stop command.
	if res.Duration-stopped > 700*time.Millisecond {
		t.Fatalf("stopped at %v in the preview, recorded %v", stopped, res.Duration)
	}
}

func TestCapture(t *testing.T) {
	ff := captureFFmpeg(t)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	cam := camera{inputs: [][]string{{"-re", "-f", "lavfi", "-i", "testsrc2=size=640x480:rate=30", "-re", "-f", "lavfi", "-i", "sine=frequency=440"}}, audio: "1:a"}
	commands := make(chan Command, 1)
	var switched, finished, sound bool
	res, err := record(ctx, ff, []camera{cam, cam}, commands, func(f Frame) {
		sound = sound || f.Level > 0
		if !switched && f.Duration >= 500*time.Millisecond {
			commands <- Switch
			switched = true
		}
		if !finished && f.Duration >= 1400*time.Millisecond {
			commands <- Finish
			finished = true
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(res.Path)
	if !sound || !switched || !finished || res.Full || res.Duration < time.Second {
		t.Fatalf("level %v duration %v", sound, res.Duration)
	}
	if _, err := jpeg.Decode(bytes.NewReader(res.Thumbnail)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(res.Path)
	if err != nil || bytes.Index(data, []byte("moov")) >= bytes.Index(data, []byte("mdat")) || !bytes.Contains(data, []byte("avc1")) {
		t.Fatal("not streaming H.264")
	}
}

func TestLimitAndCancellation(t *testing.T) {
	ff := captureFFmpeg(t)
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(key, dir)
	}
	cam := camera{inputs: [][]string{{"-f", "lavfi", "-i", "color=size=640x480:rate=15", "-f", "lavfi", "-i", "sine=frequency=440"}}, audio: "1:a"}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	interrupted, stop := context.WithCancel(ctx)
	defer stop()
	_, err := record(interrupted, ff, []camera{cam}, nil, func(Frame) { stop() })
	if err != context.Canceled {
		t.Fatalf("cancel: %v", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("left %v, %v", files, err)
	}
	res, err := record(ctx, ff, []camera{cam}, nil, func(Frame) {})
	if err != nil {
		t.Fatal(err)
	}
	media, err := video.ProbeMedia(ctx, res.Path, ff)
	if err != nil || !res.Full || media.Duration > Limit || media.Duration < Limit-100*time.Millisecond {
		t.Fatalf("full %v, duration %v, %v", res.Full, media.Duration, err)
	}
}
