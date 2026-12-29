// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/roundvideo"
)

// The window drops a recording whose composer it no longer draws. One that
// waits for its date, in the menu of Send or the calendar, is still there:
// it was dropped as soon as either opened, without a word.
func TestScheduledRecordingStaysInWindow(t *testing.T) {
	for _, video := range []bool{false, true} {
		for _, section := range []bool{false, true} {
			h := newColumnHarness(t, image.Pt(1000, 800))
			h.a.open(chatPick{ID: 2})
			h.frames(3)
			s := h.a.store.(*mockstore.Store)
			at := time.Now().AddDate(0, 0, 1)
			if err := s.Send(t.Context(), 2, model.OutgoingMessage{RandomID: 1, Text: "first", Schedule: model.Schedule{At: at}}); err != nil {
				t.Fatal(err)
			}
			p := h.a.history
			waitFor(t, "the queue", h.frame, func() bool { return len(p.scheduled.items) == 1 })
			if section {
				p.openScheduled()
				h.frames(2)
			}
			c := p.composer
			c.voice.record = func(context.Context, string) (voiceRecorder, error) { return &fakeRecorder{}, nil }
			c.voice.encode = func(_ context.Context, _ string, _ []int16, path string) error {
				return os.WriteFile(path, []byte("OggS"), 0o600)
			}
			path := filepath.Join(t.TempDir(), "round.mp4")
			c.control.capture = func(ctx context.Context, _ string, commands <-chan roundvideo.Command, update func(roundvideo.Frame)) (roundvideo.Result, error) {
				update(roundvideo.Frame{Duration: time.Second})
				select {
				case <-ctx.Done():
					return roundvideo.Result{}, ctx.Err()
				case <-commands:
					return roundvideo.Result{Path: path, Thumbnail: []byte("jpg"), Duration: time.Second}, os.WriteFile(path, []byte("mp4"), 0o600)
				}
			}
			c.control.video = video
			c.startRecording(localization.For("ru"))
			waitFor(t, "recording", h.frame, func() bool { return c.control.phase == recordActive })
			h.frames(3)
			r := c.recording
			if section {
				c.send.click.Click()
			} else {
				// As a right click on Send.
				r.waiting = true
				if !video {
					c.finishRecording()
				}
			}
			menu := func() *sendMenu {
				if c.recording != r {
					t.Fatalf("video %t, section %t: the recording was dropped", video, section)
				}
				return r.menu
			}
			if !section {
				waitFor(t, "the menu", h.frame, func() bool { return menu() != nil && menu().open })
				h.frames(3)
				menu().later.click.Click()
			}
			waitFor(t, "the calendar", h.frame, func() bool { return menu() != nil && menu().dialog.modal.Shown() })
			h.frames(3)
			menu().dialog.confirm.click.Click()
			waitFor(t, "the recording scheduled", h.frame, func() bool { return len(p.scheduled.items) == 2 })
			if err := c.draft(2).err; err != nil {
				t.Fatal(err)
			}
		}
	}
}
