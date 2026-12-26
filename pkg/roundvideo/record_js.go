// SPDX-License-Identifier: Unlicense OR MIT

package roundvideo

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"strconv"
	"strings"
	"syscall/js"
	"time"

	"komarugram/internal/pagevideo"
	"komarugram/pkg/mp4"
	"komarugram/pkg/voice"
)

const (
	// still is the size of the stills of the camera.
	still = 480
	// settle is how long after a camera opened stills of it are taken: they
	// are what shows while the preview fades in.
	settle = time.Second
	// opening and silence are how long an open camera may give nothing, at
	// first and later.
	opening = 20 * time.Second
	silence = 5 * time.Second
)

// Record runs off the window's drawing. The caller owns the returned file. The
// page records and encodes (web/recorder.js); the file is made here.
func Record(ctx context.Context, _ string, commands <-chan Command, update func(Frame)) (Result, error) {
	if !voice.PageRecords(true) {
		return Result{}, ErrUnsupported
	}
	job := voice.StartPage("round")
	defer job.Close()
	var (
		frame  Frame
		opened time.Time
		page   *pagevideo.Clip
	)
	defer func() {
		if page != nil {
			page.Close()
		}
	}()
	// The user may take any time to answer the browser about the camera.
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-timer.C:
			return Result{}, ErrDevice
		case command := <-commands:
			switch command {
			case Finish:
				job.Controls.Call("finish")
			case Switch:
				job.Controls.Call("flip")
				timer.Reset(opening)
			}
		case report := <-job.Reports():
			if err := voice.Problem(report, ErrCamera); errors.Is(err, voice.ErrNoEncoder) {
				return Result{}, fmt.Errorf("%w: %w", ErrUnsupported, err)
			} else if err != nil {
				if report.Get("reason").String() == "short" {
					return Result{}, ErrShort
				}
				if report.Get("reason").String() == "device" {
					err = fmt.Errorf("%w: %w", ErrDevice, err)
				}
				return Result{}, err
			}
			switch report.Get("op").String() {
			case "camera":
				timer.Reset(opening)
				next, err := pagevideo.OpenStream(ctx, report.Get("stream"), report.Get("mirror").Bool(), image.Pt(still, still),
					func(im image.Image) { frame.Image, _ = im.(*image.RGBA) }, func() {})
				if err != nil {
					return Result{}, fmt.Errorf("%w: %w", ErrDevice, err)
				}
				if page != nil {
					page.Close()
				}
				page, opened = next, time.Now()
				frame.Page, frame.Multiple = page, report.Get("multiple").Bool()
			case "level":
				timer.Reset(silence)
				frame.Level = float32(report.Get("level").Float())
				frame.Duration = time.Duration(report.Get("duration").Float() * float64(time.Second))
				if page == nil {
					continue
				}
				if time.Since(opened) < settle {
					page.Keep(image.Pt(still, still))
				}
				update(frame)
			case "done":
				if page != nil {
					// It is what the message flies into the history with.
					page.Keep(image.Pt(still, still))
					update(frame)
				}
				return write(report)
			}
		}
	}
}

// write makes the file of what the page recorded.
func write(report js.Value) (Result, error) {
	rate := uint32(report.Get("rate").Int())
	samples := uint64(report.Get("samples").Int())
	length := time.Duration(samples) * time.Second / time.Duration(rate)
	if length < minimum {
		return Result{}, ErrShort
	}
	pictures, sound := voice.ReadPackets(report.Get("video")), voice.ReadPackets(report.Get("audio"))
	video, err := videoTrack(pictures, report.Get("side").Int(), length)
	if err != nil {
		return Result{}, err
	}
	file, err := os.CreateTemp("", "komarugram-round-*.mp4")
	if err != nil {
		return Result{}, err
	}
	err = mp4.Mux(file, video, soundTrack(sound, rate, samples))
	if err = errors.Join(err, file.Close()); err != nil {
		os.Remove(file.Name())
		return Result{}, err
	}
	return Result{
		Path: file.Name(), Duration: length, Full: report.Get("full").Bool(),
		Thumbnail: voice.Bytes(report.Get("thumbnail")),
	}, nil
}

// videoTrack is the track of pictures, the last of them shown until length.
func videoTrack(pictures voice.Packets, side int, length time.Duration) (mp4.MuxTrack, error) {
	const scale = 90000
	t := mp4.MuxTrack{Codec: mp4.MuxH264, Config: pictures.Config, Width: side, Height: side, Timescale: scale}
	if level, ok := strings.CutPrefix(pictures.Codec, "vp09."); ok {
		// vp09.PROFILE.LEVEL.DEPTH
		parts := strings.Split(level, ".")
		if len(parts) < 2 {
			return t, fmt.Errorf("%w: codec %q", ErrDevice, pictures.Codec)
		}
		t.Codec, t.Config = mp4.MuxVP9, nil
		for _, part := range parts[:2] {
			n, err := strconv.ParseUint(part, 10, 8)
			if err != nil {
				return t, fmt.Errorf("%w: codec %q", ErrDevice, pictures.Codec)
			}
			t.Config = append(t.Config, byte(n))
		}
	}
	end := int64(length.Seconds() * scale)
	at := func(i int) int64 {
		if i == len(pictures.Data) {
			return end
		}
		return min(end, int64((pictures.Times[i]-pictures.Times[0])/1e6*scale))
	}
	for i, data := range pictures.Data {
		if i > 0 && at(i) >= end {
			// Taken after the last of the sound.
			break
		}
		long := uint32(max(1, at(i+1)-int64(t.Length)))
		t.Samples = append(t.Samples, mp4.MuxSample{Data: data, Duration: long, Keyframe: pictures.Keys[i]})
		t.Length += uint64(long)
	}
	return t, nil
}

// soundTrack is the track of sound, encoded from samples of rate.
func soundTrack(sound voice.Packets, rate uint32, samples uint64) mp4.MuxTrack {
	t := mp4.MuxTrack{Codec: mp4.MuxAAC, Config: sound.Config, Channels: 1, Timescale: rate, Length: samples}
	unit := func(int) uint32 { return 1024 }
	if sound.Codec == "opus" {
		// Opus plays at 48 kHz, whatever it was made of.
		t.Codec, t.Config, t.Timescale = mp4.MuxOpus, sound.OpusHead(rate), 48000
		t.Skip = uint64(t.Config[10]) | uint64(t.Config[11])<<8
		t.Length = samples * 48000 / uint64(rate)
		unit = func(i int) uint32 {
			if long := sound.Lengths[i]; long > 0 {
				return uint32(long*48/1000 + 0.5)
			}
			return 960
		}
	}
	for i, data := range sound.Data {
		t.Samples = append(t.Samples, mp4.MuxSample{Data: data, Duration: unit(i), Keyframe: true})
	}
	return t
}
