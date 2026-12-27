// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js && (!android || !cgo)

package camera

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"komarugram/pkg/program"
	"komarugram/pkg/video"
	"komarugram/pkg/voice"
)

var (
	avDevice     = regexp.MustCompile(`\[(\d+)\] (.+)$`)
	directDevice = regexp.MustCompile(`"([^"]+)" \((audio|video)\)`)
)

// Devices are the names FFmpeg knows the cameras and the microphones by. The
// microphones of Linux are not among them.
func Devices(ctx context.Context, ffmpeg string) (videos, audios []string, err error) {
	var args []string
	switch runtime.GOOS {
	case "linux":
		paths, _ := filepath.Glob("/dev/video[0-9]*")
		for _, path := range paths {
			// UVC devices can expose a second node for metadata alone.
			if index, err := os.ReadFile(filepath.Join("/sys/class/video4linux", filepath.Base(path), "index")); err == nil && strings.TrimSpace(string(index)) != "0" {
				continue
			}
			videos = append(videos, path)
		}
		if len(videos) == 0 {
			return nil, nil, ErrCamera
		}
		return videos, nil, nil
	case "darwin":
		if !Authorized() {
			return nil, nil, ErrAccess
		}
		args = []string{"-hide_banner", "-f", "avfoundation", "-list_devices", "true", "-i", ""}
	case "windows":
		args = []string{"-hide_banner", "-list_devices", "true", "-f", "dshow", "-i", "dummy"}
	default:
		// Haiku's FFmpeg has lavfi only. Media Kit's voice helper has no video input.
		return nil, nil, errors.ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := program.CommandContext(ctx, ffmpeg, args...)
	program.Group(cmd)
	var b bytes.Buffer
	cmd.Stderr = &b
	_ = cmd.Run() // Device enumeration exits with a non-zero status.
	videos, audios = parseDevices(b.String(), runtime.GOOS == "darwin")
	if len(videos) == 0 {
		return nil, nil, ErrCamera
	}
	return videos, audios, nil
}

func parseDevices(list string, mac bool) (videos, audios []string) {
	audio := false
	for _, line := range strings.Split(list, "\n") {
		if mac {
			if strings.Contains(line, "AVFoundation audio devices") {
				audio = true
				continue
			}
			if m := avDevice.FindStringSubmatch(line); m != nil {
				if audio {
					audios = append(audios, m[1])
				} else if !strings.HasPrefix(m[2], "Capture screen") {
					videos = append(videos, m[1])
				}
			}
		} else if m := directDevice.FindStringSubmatch(line); m != nil {
			if m[2] == "audio" {
				audios = append(audios, m[1])
			} else {
				videos = append(videos, m[1])
			}
		}
	}
	return videos, audios
}

// Sources are the cameras of the machine. ffmpeg is the program the user set,
// "" for the one found.
func Sources(ctx context.Context, ffmpeg string) ([]Source, error) {
	ff := video.ResolveFFmpeg(ffmpeg)
	if ff == "" {
		return nil, voice.ErrNoFFmpeg
	}
	videos, _, err := Devices(ctx, ff)
	if err != nil {
		return nil, err
	}
	var out []Source
	for _, name := range videos {
		var inputs [][]string
		switch runtime.GOOS {
		case "linux":
			inputs = [][]string{{"-f", "v4l2", "-i", name}}
		case "darwin":
			for _, rate := range []string{"30", "25", "15"} {
				inputs = append(inputs, []string{"-f", "avfoundation", "-framerate", rate, "-i", name + ":none"})
			}
		default:
			// Its buffer is dropped from rather than the pictures held up.
			inputs = [][]string{{"-f", "dshow", "-rtbufsize", "64M", "-i", "video=" + name}}
		}
		out = append(out, Source{Front: true, run: func(ctx context.Context, size image.Point, take func(*image.YCbCr)) error {
			return capture(ctx, ff, inputs, size, take)
		}})
	}
	return out, nil
}

// capture reads the first of inputs that gives pictures, until ctx ends.
func capture(ctx context.Context, ff string, inputs [][]string, size image.Point, take func(*image.YCbCr)) error {
	var errs []error
	for _, input := range inputs {
		came, err := read(ctx, ff, input, size, take)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if came {
			return err
		}
		errs = append(errs, err)
	}
	if !Authorized() {
		return ErrAccess
	}
	return errors.Join(errs...)
}

func read(ctx context.Context, ff string, input []string, size image.Point, take func(*image.YCbCr)) (came bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := append([]string{"-hide_banner", "-nostdin", "-loglevel", "error", "-fflags", "nobuffer"}, input...)
	args = append(args,
		"-vf", fmt.Sprintf("fps=%d,scale=%[2]d:%[3]d:force_original_aspect_ratio=increase:out_color_matrix=bt601:out_range=tv,crop=%[2]d:%[3]d,setsar=1", Rate, size.X, size.Y),
		"-threads:v", "1", "-c:v", "rawvideo", "-pix_fmt", "yuv420p", "-f", "rawvideo", "pipe:1")
	cmd := program.CommandContext(ctx, ff, args...)
	program.Group(cmd)
	var stderr tail
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	if err := cmd.Start(); err != nil {
		return false, err
	}
	// A camera another program holds may open and say nothing.
	late := time.AfterFunc(opening, cancel)
	defer late.Stop()
	for {
		p := image.NewYCbCr(image.Rectangle{Max: size}, image.YCbCrSubsampleRatio420)
		for _, plane := range [][]byte{p.Y, p.Cb, p.Cr} {
			if _, err = io.ReadFull(out, plane); err != nil {
				break
			}
		}
		if err != nil {
			break
		}
		came = true
		late.Reset(silence)
		take(p)
	}
	cancel()
	_ = cmd.Wait()
	return came, fmt.Errorf("%w: %s", stderr.reason(), strings.TrimSpace(string(stderr.text)))
}

// tail keeps the end of what a program says.
type tail struct{ text []byte }

func (t *tail) Write(b []byte) (int, error) {
	t.text = append(t.text, b...)
	t.text = append([]byte(nil), t.text[max(0, len(t.text)-1000):]...)
	return len(b), nil
}

// reason is what FFmpeg's words come to.
func (t *tail) reason() error {
	line := strings.ToLower(string(t.text))
	for _, r := range []struct {
		says string
		err  error
	}{
		{"permission denied", ErrAccess}, {"not permitted", ErrAccess}, {"not authorized", ErrAccess}, {"access is denied", ErrAccess},
		{"device or resource busy", ErrBusy}, {"already in use", ErrBusy}, {"could not run graph", ErrBusy},
		{"no such file", ErrCamera}, {"could not find video device", ErrCamera},
	} {
		if strings.Contains(line, r.says) {
			return r.err
		}
	}
	return ErrDevice
}
