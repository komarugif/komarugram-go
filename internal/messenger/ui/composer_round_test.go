// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/roundvideo"
)

func pressRecord(t *testing.T, h *composerHarness, button pointer.Buttons) f32.Point {
	t.Helper()
	key := "record.voice"
	if h.p.composer.videoMode() {
		key = "record.video"
	}
	pos := hoverLabel(t, &h.router, localization.For("ru").T(key))
	h.frame()
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: button, Position: pos})
	h.frame()
	return pos
}

func releaseRecord(h *composerHarness, pos f32.Point) {
	h.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos})
	h.frame()
	h.frame()
}

func TestRecordGesture(t *testing.T) {
	for _, test := range []string{"short", "hold", "leave", "focus", "menu"} {
		t.Run(test, func(t *testing.T) {
			h := newComposerHarness(t)
			c := h.p.composer
			b := &c.control
			starts := 0
			c.voice.record = func(context.Context, string) (voiceRecorder, error) { starts++; return &fakeRecorder{}, nil }
			if test == "menu" {
				pos := pressRecord(t, h, pointer.ButtonSecondary)
				releaseRecord(h, pos)
				h.now = h.now.Add(time.Second)
				h.frame()
				clickLabel(t, &h.router, localization.For("ru").T("record.to_video"), 0)
				h.frame()
				if !b.video || b.open || starts != 0 {
					t.Fatal("menu did not change mode")
				}
				return
			}
			pos := pressRecord(t, h, pointer.ButtonPrimary)
			switch test {
			case "hold":
				if b.phase != recordHolding {
					t.Fatal("press did not start hold")
				}
				h.now = b.held.Add(recordHoldDelay - time.Millisecond)
				h.frame()
				if starts != 0 {
					t.Fatal("early start")
				}
				h.now = b.held.Add(recordHoldDelay)
				h.frame()
				if starts != 1 {
					t.Fatal("did not start after the hold")
				}
			case "leave":
				h.router.Queue(pointer.Event{Kind: pointer.Move, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: f32.Point{}})
				h.frame()
				h.now = h.now.Add(time.Second)
				h.frame()
			case "focus":
				b.cancelHold()
			}
			releaseRecord(h, pos)
			if (test == "short") != b.video {
				t.Fatalf("video=%v", b.video)
			}
			if test == "hold" {
				if starts != 1 || c.recording == nil {
					t.Fatalf("starts=%d recording=%v", starts, c.recording)
				}
			} else if starts != 0 {
				t.Fatal("unexpected capture")
			}
		})
	}
}

func TestRoundCaptureLifecycle(t *testing.T) {
	for _, test := range []string{"cancel", "fail", "send", "revoke", "limit", "chat"} {
		t.Run(test, func(t *testing.T) {
			h := newComposerHarness(t)
			c := h.p.composer
			if test == "send" {
				h.animate = true
				h.withHeader = true
				c.control.window = new(recordingLayer)
				h.over = c.control.window.draw
			}
			rights := restrictComposer(h, model.SendPermissions{Default: model.SendVoice | model.SendVideo})
			if !c.videoMode() || c.control.video {
				t.Fatal("round-only chat changed preference")
			}
			finished := make(chan struct{})
			path := filepath.Join(t.TempDir(), "round.mp4")
			c.control.capture = func(ctx context.Context, _ string, commands <-chan roundvideo.Command, update func(roundvideo.Frame)) (roundvideo.Result, error) {
				defer close(finished)
				if test == "fail" {
					return roundvideo.Result{}, roundvideo.ErrAccess
				}
				if test != "cancel" {
					update(roundvideo.Frame{Image: image.NewRGBA(image.Rect(0, 0, 20, 20)), Duration: time.Second})
				}
				if test != "limit" {
					select {
					case <-ctx.Done():
						return roundvideo.Result{}, ctx.Err()
					case <-commands:
					}
				}
				return roundvideo.Result{Path: path, Thumbnail: []byte("jpeg"), Duration: time.Second, Full: test == "limit"}, os.WriteFile(path, []byte("mp4"), 0600)
			}
			c.micClick.click.Click()
			h.frame()
			frame := func() { h.frame() }
			if test == "fail" {
				waitFor(t, "camera error", frame, func() bool { return c.draft(1).err != nil })
				if c.recording != nil {
					t.Fatal("failed session remained active")
				}
				return
			}
			if test == "cancel" {
				c.voiceCancel.click.Click()
			} else {
				waitFor(t, "camera", frame, func() bool { return c.control.phase == recordActive || c.control.phase == recordReview })
				switch test {
				case "revoke":
					rights.rights.Default = model.SendRoundVideo
				case "chat":
					h.chat = 2
				case "limit":
					waitFor(t, "review", frame, func() bool { return c.control.phase == recordReview })
					if c.draft(1).pending != nil {
						t.Fatal("sent at limit without confirmation")
					}
					c.send.click.Click()
				default:
					// The camera may be there before a frame of the
					// recording was drawn, which starts the fade.
					h.frame()
					h.now = h.now.Add(time.Second)
					h.frame()
					if c.control.shade != 1 {
						t.Fatal("missing recording backdrop")
					}
					clickLabel(t, &h.router, localization.For("ru").T("composer.send"), 0)
				}
			}
			waitFor(t, "capture stopped", frame, func() bool {
				select {
				case <-finished:
					return c.recording == nil
				default:
					return false
				}
			})
			if test == "send" {
				a := &c.control.departure
				now := h.now
				waitFor(t, "flight from preview", func() { h.now = now; h.frame() }, func() bool { return a.flight != nil })
				h.now = now.Add(100 * time.Millisecond)
				h.frame()
				if a.progress <= 0 || a.progress >= 1 || c.control.still == nil {
					t.Fatal("sent recording lost its preview in flight")
				}
				h.now = now.Add(time.Second)
				h.frame()
				if a.flight != nil || c.control.still != nil {
					t.Fatal("preview retained after landing")
				}
			}
			if test == "send" || test == "limit" {
				waitFor(t, "mock delivery", frame, func() bool { return !c.draft(1).sending })
				if c.draft(1).err != nil {
					t.Fatal(c.draft(1).err)
				}
				messages := h.p.source.History(1).Messages
				if m := messages[len(messages)-1]; m.Kind != model.MessageRound || m.Media.Duration != time.Second {
					t.Fatal("missing video message")
				}
				waitFor(t, "removed temporary copy", frame, func() bool { _, err := os.Stat(path); return os.IsNotExist(err) })
			}
		})
	}
}

func renderRecord(t *testing.T, h *composerHarness, view string) {
	h.chat = 2
	c := h.p.composer
	c.pickerOpen = false
	c.control.video = view != "round-mic"
	h.light = view == "round-light"
	h.animate = view == "round-send"
	if view == "round-send" || view == "round-dark" || view == "round-light" || view == "round-narrow" || view == "round-switch" {
		h.withHeader = true
		h.kind, h.chatTitle = model.KindUser, "Анна Смирнова"
		c.control.window = new(recordingLayer)
		h.over = c.control.window.draw
	}
	if view == "round-narrow" {
		h.size = image.Pt(328, 480)
	}
	h.frame()
	switch view {
	case "round-mic", "round-camera":
		return
	case "round-hover":
		hoverLabel(t, &h.router, localization.For("ru").T("record.video"))
	case "round-press", "round-hold":
		pressRecord(t, h, pointer.ButtonPrimary)
	case "round-menu":
		pos := pressRecord(t, h, pointer.ButtonSecondary)
		releaseRecord(h, pos)
		h.now = h.now.Add(time.Second)
		h.frame()
		hoverLabel(t, &h.router, localization.For("ru").T("record.to_voice"))
	default:
		f, err := os.Open("assets/logo.png")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		img, err := png.Decode(f)
		if err != nil {
			t.Fatal(err)
		}
		frame := image.NewRGBA(img.Bounds())
		draw.Draw(frame, frame.Bounds(), img, img.Bounds().Min, draw.Src)
		c.control.phase = recordActive
		c.recording = &voiceRecording{chat: h.chat, round: &roundSession{cancel: func() {}, frame: roundvideo.Frame{Image: frame, Multiple: true, Duration: 17 * time.Second, Level: .6}}}
		for i := range 160 {
			c.recording.levels = append(c.recording.levels, float32((i*37)%57)/80)
		}
		h.frame()
		h.now = h.now.Add(time.Second)
		h.frame()
		if view == "round-switch" {
			hoverLabel(t, &h.router, localization.For("ru").T("record.camera"))
		}
	}
}

func renderRoundSend(t *testing.T, h *composerHarness) {
	c := h.p.composer
	s := c.recording.round
	path := filepath.Join(t.TempDir(), "round.mp4")
	if err := os.WriteFile(path, []byte("mp4"), 0600); err != nil {
		t.Fatal(err)
	}
	thumb, err := os.ReadFile("assets/logo.png")
	if err != nil {
		t.Fatal(err)
	}
	s.ready = &roundvideo.Result{Path: path, Duration: s.frame.Duration, Thumbnail: thumb}
	c.send.click.Click()
	now := h.now
	waitFor(t, "round flight", func() { h.now = now; h.frame() }, func() bool { return c.control.departure.flight != nil })
	h.now = now.Add(90 * time.Millisecond)

}
