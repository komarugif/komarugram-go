// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/gpu/headless"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// TRANSCRIPT_PNG_DIR also saves the collapsed and expanded rows.
func TestAttachedTranscriptRow(t *testing.T) {
	renderingWith(t, "TRANSCRIPT_PNG_DIR", func(t *testing.T) {
		for _, mode := range []string{"light", "dark"} {
			h := newMenuHarness(t, func(_ *menuStore, msgs []model.Message) {
				for i, kind := range []model.MessageKind{model.MessageVoice, model.MessageRound} {
					m := &msgs[i]
					m.Kind, m.Text, m.Outgoing = kind, "", i == 1
					m.Media = &model.MessageMedia{ID: "voice", MIMEType: "audio/ogg", Duration: 12 * time.Second, Waveform: []byte{2, 18, 42, 23, 71, 104, 181, 37}}
					m.Transcript = &model.Transcript{Text: "I have the tickets for Saturday. Shall we meet by the fountain in front of the station at half past six? We can walk to the theater from there."}
					if i == 1 {
						m.Media = &model.MessageMedia{ID: "round", MIMEType: "video/mp4", Duration: 4 * time.Second, Width: 240, Height: 240}
						m.Transcript = &model.Transcript{Text: "See you by the fountain!"}
					}
				}
			})
			h.width, h.dark = 380, mode == "dark"
			h.frames(5)
			r := h.page.rows[1]
			if r == nil || r.transcript == nil || r.transcript.expanded || h.page.unwrapped(h.page.messages[1]) {
				t.Fatal("expected a collapsed voice transcript and a wrapped video message")
			}
			if !strings.Contains(foundText(h.page.messages[0], localization.For("en")), "fountain") {
				t.Fatal("missing search preview")
			}
			shot := func(name, key string) {
				t.Helper()
				if dir := os.Getenv("TRANSCRIPT_PNG_DIR"); dir != "" {
					if err := os.MkdirAll(dir, 0755); err != nil {
						t.Fatal(err)
					}
					hoverLabel(t, &h.router, localization.For("en").T(key))
					h.frames(16)
					size := image.Pt(h.width, 700)
					win, err := headless.NewWindow(size.X, size.Y)
					if err != nil {
						t.Fatal(err)
					}
					defer win.Release()
					saveInfoFrame(t, win, h.ops, size, filepath.Join(dir, mode+"-"+name+".png"))
				}
			}
			shot("collapsed", "history.transcript_show")
			height := r.bodySize.Y
			r.transcript.toggle.click.Click()
			h.frames(5)
			if !r.transcript.expanded || r.bodySize.Y <= height {
				t.Fatal("transcript did not expand")
			}
			shot("expanded", "history.transcript_hide")
			r.transcript.toggle.click.Click()
			h.frames(5)
			if r.transcript.expanded || r.bodySize.Y != height {
				t.Fatal("transcript did not collapse")
			}
			search := chatSearch{results: h.page.messages[:1]}
			search.show(h.page, 0)
			h.frames(5)
			if !r.transcript.expanded {
				t.Fatal("search hit stayed collapsed")
			}
		}
	})
}
