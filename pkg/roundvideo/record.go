// SPDX-License-Identifier: Unlicense OR MIT

// Package roundvideo records square Telegram video messages. The display
// mask belongs to the player. Only the latest preview leaves the encoder.
package roundvideo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"komarugram/internal/crash"
	"komarugram/pkg/program"
	"komarugram/pkg/video"
)

const (
	Side    = 400
	Limit   = time.Minute
	minimum = 200 * time.Millisecond
	preview = 240
)

type Command int

const (
	Finish Command = iota + 1
	Switch
)

type Frame struct {
	Image    *image.RGBA
	Duration time.Duration
	Level    float32
	Multiple bool
}

type Result struct {
	Path      string
	Duration  time.Duration
	Thumbnail []byte
	Full      bool
}

// Record runs off the window thread. The caller owns the returned file.
func Record(ctx context.Context, custom string, commands <-chan Command, update func(Frame)) (Result, error) {
	// A browser cannot launch FFmpeg, even if it is installed on the host.
	if runtime.GOOS == "js" {
		return Result{}, ErrUnsupported
	}
	ff := video.ResolveFFmpeg(custom)
	if ff == "" || video.ResolveFFprobe(ff) == "" {
		return Result{}, ErrEncoder
	}
	if _, err := video.CheckFFmpeg(ctx, ff); err != nil || !video.HasEncoder(ff, "libx264") || !video.HasEncoder(ff, "aac") {
		return Result{}, ErrEncoder
	}
	cams, err := devices(ctx, ff)
	if err != nil {
		return Result{}, err
	}
	result, err := record(ctx, ff, cams, commands, update)
	if err != nil && ctx.Err() == nil && !authorized() {
		return Result{}, ErrAccess
	}
	return result, err
}

func record(ctx context.Context, ff string, cams []camera, commands <-chan Command, update func(Frame)) (Result, error) {
	dir, err := os.MkdirTemp("", "komarugram-round-*")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(dir)
	var result Result
	var list strings.Builder
	var elapsed time.Duration
	var parts int
	var first *image.RGBA
	for index := 0; ; index++ {
		cam := cams[index%len(cams)]
		name := fmt.Sprintf("%d.mp4", index)
		path := filepath.Join(dir, name)
		var command Command
		var last Frame
		for _, input := range cam.inputs {
			command, err = segment(ctx, ff, path, input, cam.audio, Limit-elapsed, commands, func(f Frame) {
				// Allow a camera's exposure to settle before taking its thumbnail.
				if first == nil || index == 0 && f.Duration <= 400*time.Millisecond {
					first = f.Image
				}
				f.Multiple = len(cams) > 1
				f.Duration += elapsed
				last = f
				update(f)
			})
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			if err == nil || last.Image != nil || errors.Is(err, ErrEncoder) || errors.Is(err, io.ErrShortWrite) || errors.Is(err, ErrAccess) || errors.Is(err, ErrBusy) || errors.Is(err, ErrShort) {
				break
			}
		}
		if err != nil {
			return result, err
		}
		if first == nil {
			return result, ErrShort
		}
		media, err := video.ProbeMedia(ctx, path, ff)
		if err != nil || !media.Sound || media.Width != Side || media.Height != Side || media.Duration <= 0 {
			return result, ErrDevice
		}
		parts++
		elapsed += media.Duration
		fmt.Fprintf(&list, "file %s\n", name)
		if command == Switch && Limit-elapsed > minimum {
			continue
		}
		if command == 0 && elapsed < Limit-250*time.Millisecond {
			return result, ErrDevice
		}
		result.Full = command != Finish
		break
	}
	if elapsed < minimum {
		return result, ErrShort
	}
	var thumb bytes.Buffer
	if err := jpeg.Encode(&thumb, first, &jpeg.Options{Quality: 80}); err != nil {
		return result, err
	}
	result.Thumbnail = thumb.Bytes()
	file, err := os.CreateTemp("", "komarugram-round-*.mp4")
	if err != nil {
		return result, err
	}
	path := file.Name()
	defer func() {
		if result.Path == "" {
			os.Remove(path)
		}
	}()
	if err := file.Close(); err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if parts == 1 && elapsed <= Limit {
		// Keep the original AAC edit list (including its encoder delay).
		if err := os.Rename(filepath.Join(dir, "0.mp4"), path); err != nil {
			return result, err
		}
	} else {
		// The concat demuxer shifts the first frame by AAC priming. Leave
		// room for the last whole video packet when copying at the limit.
		manifest := filepath.Join(dir, "parts.txt")
		if err := os.WriteFile(manifest, []byte(list.String()), 0600); err != nil {
			return result, err
		}
		cmd := program.CommandContext(ctx, ff, "-nostdin", "-v", "error", "-y", "-f", "concat", "-safe", "1", "-i", manifest, "-c", "copy", "-t", "59.930", "-movflags", "+faststart", path)
		program.Group(cmd)
		meter := new(levelMeter)
		cmd.Stderr = meter
		if err := cmd.Run(); err != nil {
			if meter.err != nil {
				return result, meter.err
			}
			return result, err
		}
	}
	media, err := video.ProbeMedia(ctx, path, ff)
	if err != nil || !media.Sound || media.AudioCodec != "aac" || media.Width != Side || media.Height != Side || media.Duration < minimum || media.Duration > Limit {
		return result, ErrEncoder
	}
	result.Duration = media.Duration
	result.Path = path
	return result, nil
}

// segment splits a single capture into an MP4 and a small raw preview.
// astats measures the audio being encoded, without opening another mic.
func segment(ctx context.Context, ff, path string, input []string, audio string, left time.Duration, commands <-chan Command, update func(Frame)) (Command, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	limit := strconv.FormatFloat(left.Seconds(), 'f', 6, 64)
	args := append([]string{"-hide_banner", "-nostats", "-y", "-stdin", "-xerror"}, input...)
	args = append(args, "-filter_complex",
		fmt.Sprintf("[0:v]crop='min(iw,ih)':'min(iw,ih)',scale=%d:%d,setsar=1,hflip,split[v][p];[p]fps=15,scale=%d:%d,format=rgba[preview]", Side, Side, preview, preview),
		"-map", "[v]", "-map", audio, "-af", "aresample=48000:async=1000:first_pts=0,astats=metadata=1:reset=1:measure_perchannel=none:measure_overall=Peak_level,ametadata=mode=print:key=lavfi.astats.Overall.Peak_level",
		"-c:v", "libx264", "-preset", "veryfast", "-tune", "zerolatency", "-pix_fmt", "yuv420p", "-crf", "23", "-fpsmax", "30", "-c:a", "aac", "-ac", "1", "-b:a", "64k", "-video_track_timescale", "90000", "-movflags", "+faststart", "-t", limit, path,
		// Frame threading queues the first burst of preview frames when the
		// camera starts after the mic. At 15 fps each queued frame costs 67 ms.
		"-map", "[preview]", "-c:v", "rawvideo", "-threads:v", "1", "-pix_fmt", "rgba", "-f", "rawvideo", "-t", limit, "pipe:1")
	cmd := program.CommandContext(ctx, ff, args...)
	program.Group(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	defer stdin.Close()
	meter := new(levelMeter)
	cmd.Stderr = meter
	frames := make(chan Frame, 1)
	cmd.Stdout = &frameWriter{frames: frames, meter: meter}
	if err = cmd.Start(); err != nil {
		return 0, err
	}
	done := make(chan error, 1)
	go func() {
		defer crash.Recover("round encoder", func(p *crash.Panic) { done <- p })
		done <- cmd.Wait()
	}()
	defer func() {
		cancel()
		if done != nil {
			<-done
		}
	}()
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	var command Command
	var seen bool
	for {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-timer.C:
			return 0, ErrDevice
		case f := <-frames:
			seen = true
			if command == 0 {
				timer.Reset(5 * time.Second)
			}
			update(f)
		case command = <-commands:
			commands = nil
			timer.Reset(5 * time.Second)
			_, _ = io.WriteString(stdin, "q\n")
		case err := <-done:
			done = nil
			if err != nil {
				if meter.err != nil {
					return command, meter.err
				}
				if command != 0 && !seen {
					return command, ErrShort
				}
				return command, fmt.Errorf("%w: %v", ErrDevice, err)
			}
			if !seen {
				return command, ErrShort
			}
			return command, nil
		}
	}
}

type frameWriter struct {
	frames   chan Frame
	meter    *levelMeter
	img      *image.RGBA
	n, count int
}

func (w *frameWriter) Write(p []byte) (int, error) {
	size := len(p)
	for len(p) > 0 {
		if w.img == nil {
			w.img = image.NewRGBA(image.Rect(0, 0, preview, preview))
		}
		n := copy(w.img.Pix[w.n:], p)
		w.n += n
		p = p[n:]
		if w.n == len(w.img.Pix) {
			w.count++
			f := Frame{Image: w.img, Duration: time.Duration(w.count) * time.Second / 15, Level: math.Float32frombits(w.meter.level.Load())}
			select {
			case <-w.frames:
			default:
			}
			w.frames <- f
			w.img, w.n = nil, 0
		}
	}
	return size, nil
}

type levelMeter struct {
	pending string
	level   atomic.Uint32
	err     error
}

func (m *levelMeter) Write(p []byte) (int, error) {
	lines := strings.Split(m.pending+string(p), "\n")
	m.pending = lines[len(lines)-1]
	if len(m.pending) > 4096 {
		m.pending = ""
	}
	for _, line := range lines[:len(lines)-1] {
		if _, value, ok := strings.Cut(line, "lavfi.astats.Overall.Peak_level="); ok {
			if db, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
				m.level.Store(math.Float32bits(float32(math.Pow(10, db/20))))
			}
			continue
		}
		line = strings.ToLower(line)
		switch {
		case strings.Contains(line, "permission denied"), strings.Contains(line, "not permitted"), strings.Contains(line, "not authorized"):
			m.err = ErrAccess
		case strings.Contains(line, "busy"), strings.Contains(line, "already in use"):
			m.err = ErrBusy
		case strings.Contains(line, "no space left"):
			m.err = io.ErrShortWrite
		case strings.Contains(line, "error opening input file default"):
			m.err = ErrMic
		case strings.Contains(line, "unknown encoder"), strings.Contains(line, "no such filter"):
			m.err = ErrEncoder
		}
	}
	return len(p), nil
}
