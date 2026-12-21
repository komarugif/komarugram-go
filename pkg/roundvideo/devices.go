// SPDX-License-Identifier: Unlicense OR MIT

package roundvideo

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"komarugram/pkg/program"
)

var (
	ErrCamera      = errors.New("no camera")
	ErrMic         = errors.New("no microphone")
	ErrAccess      = errors.New("capture access denied")
	ErrBusy        = errors.New("capture device busy")
	ErrEncoder     = errors.New("FFmpeg, ffprobe or encoder unavailable")
	ErrShort       = errors.New("video message too short")
	ErrDevice      = errors.New("capture interrupted")
	ErrUnsupported = errors.New("no video capture backend")
)

type camera struct {
	// Each alternative opens one camera and a microphone.
	inputs [][]string
	audio  string
}

var avDevice = regexp.MustCompile(`\[(\d+)\] (.+)$`)
var directDevice = regexp.MustCompile(`"([^"]+)" \((audio|video)\)`)

func devices(ctx context.Context, ff string) ([]camera, error) {
	var args []string
	switch runtime.GOOS {
	case "linux":
		paths, _ := filepath.Glob("/dev/video[0-9]*")
		var cams []camera
		for _, path := range paths {
			// UVC devices can expose a second node for metadata alone.
			if index, err := os.ReadFile(filepath.Join("/sys/class/video4linux", filepath.Base(path), "index")); err == nil && strings.TrimSpace(string(index)) != "0" {
				continue
			}
			base := []string{"-thread_queue_size", "8", "-f", "v4l2", "-i", path}
			var cam camera
			cam.audio = "1:a"
			for _, driver := range []string{"pulse", "alsa"} {
				cam.inputs = append(cam.inputs, append(base, "-thread_queue_size", "64", "-f", driver, "-i", "default"))
			}
			cams = append(cams, cam)
		}
		if len(cams) == 0 {
			return nil, ErrCamera
		}
		return cams, nil
	case "darwin":
		if !authorized() {
			return nil, ErrAccess
		}
		args = []string{"-hide_banner", "-f", "avfoundation", "-list_devices", "true", "-i", ""}
	case "windows":
		args = []string{"-hide_banner", "-list_devices", "true", "-f", "dshow", "-i", "dummy"}
	default:
		// Haiku's FFmpeg has lavfi only. Media Kit's voice helper has no video input.
		return nil, ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := program.CommandContext(ctx, ff, args...)
	program.Group(cmd)
	var b bytes.Buffer
	cmd.Stderr = &b
	_ = cmd.Run() // Device enumeration exits with a non-zero status.
	return parseDevices(b.String(), runtime.GOOS == "darwin")
}

func parseDevices(list string, mac bool) ([]camera, error) {
	var videos, audios []string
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
	if len(videos) == 0 {
		return nil, ErrCamera
	}
	if len(audios) == 0 {
		return nil, ErrMic
	}
	var cams []camera
	for _, v := range videos {
		cam := camera{audio: "0:a"}
		if mac {
			for _, rate := range []string{"30", "25", "15"} {
				cam.inputs = append(cam.inputs, []string{"-f", "avfoundation", "-framerate", rate, "-i", v + ":" + audios[0]})
			}
		} else {
			cam.inputs = [][]string{{"-f", "dshow", "-i", "video=" + v + ":audio=" + audios[0]}}
		}
		cams = append(cams, cam)
	}
	return cams, nil
}
