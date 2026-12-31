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
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// TRANSCRIPT_PNG_DIR also saves the collapsed and expanded rows.
func TestAttachedTranscriptRow(t *testing.T) {
	renderingWith(t, "TRANSCRIPT_PNG_DIR", func(t *testing.T) {
		for _, mode := range []string{"light", "dark"} {
			messages := func(_ *menuStore, msgs []model.Message) {
				for i, kind := range []model.MessageKind{model.MessageVoice, model.MessageRound} {
					m := &msgs[i]
					m.Kind, m.Text, m.Outgoing = kind, "", mode == "light"
					m.Media = &model.MessageMedia{ID: "voice", MIMEType: "audio/ogg", Duration: 12 * time.Second, Waveform: []byte{2, 18, 42, 23, 71, 104, 181, 37}}
					m.Transcript = &model.Transcript{Text: "I have the tickets for Saturday. Shall we meet by the fountain in front of the station at half past six? We can walk to the theater from there."}
					if i == 1 {
						m.Media = &model.MessageMedia{ID: "round", MIMEType: "video/mp4", Duration: 4 * time.Second, Width: 240, Height: 240}
						m.Transcript = &model.Transcript{Text: "See you by the fountain!"}
					}
				}
			}
			plain := newMenuHarness(t, func(store *menuStore, msgs []model.Message) {
				messages(store, msgs)
				msgs[0].Transcript, msgs[1].Transcript = nil, nil
			})
			h := newMenuHarness(t, messages)
			for _, chat := range []*menuHarness{plain, h} {
				chat.width, chat.dark = 420, mode == "dark"
				chat.frames(5)
			}
			voice, round := h.page.rows[1], h.page.rows[2]
			if !h.page.unwrapped(h.page.messages[1]) {
				t.Fatal("a transcript put the video message in a bubble")
			}
			checkCollapsed := func() {
				t.Helper()
				for _, id := range []model.MessageID{1, 2} {
					row := h.page.rows[id]
					if row.transcript == nil || row.transcript.expanded {
						t.Fatalf("message %d: expected a collapsed transcript", id)
					}
					if got, want := row.bodySize.Y, plain.page.rows[id].bodySize.Y; got != want {
						t.Fatalf("message %d: collapsed height %d, without transcript %d", id, got, want)
					}
				}
			}
			checkCollapsed()
			if !strings.Contains(foundText(h.page.messages[0], localization.For("en")), "fountain") {
				t.Fatal("missing search preview")
			}
			shot := func(name string) { saveTranscriptFrame(t, h, mode+"-"+name) }
			// Exercise the actual hit targets next to the waveform and the video.
			click := func(key string, size image.Point, frame string) {
				t.Helper()
				for _, node := range semanticsOf(&h.router).controls(semantic.Button, localization.For("en").T(key)) {
					if bounds := node.Desc.Bounds; bounds.Size() == size {
						pos := center(bounds)
						h.hover(pos)
						h.frames(14)
						if frame != "" {
							shot(frame)
						}
						h.press(pointer.ButtonPrimary, pos)
						h.frames(5)
						return
					}
				}
				t.Fatalf("missing %s button of size %v", key, size)
			}
			voiceButton, roundButton := image.Pt(28, 22), image.Pt(31, 31)
			click("history.transcript_show", voiceButton, "collapsed")
			if !voice.transcript.expanded || voice.bodySize.Y <= plain.page.rows[1].bodySize.Y || round.transcript.expanded {
				t.Fatal("failed to expand just the voice transcript")
			}
			click("history.transcript_show", roundButton, "round-hover")
			if !round.transcript.expanded || round.bodySize.Y <= plain.page.rows[2].bodySize.Y {
				t.Fatal("short video transcript did not expand")
			}
			click("history.transcript_hide", roundButton, "expanded")
			click("history.transcript_hide", voiceButton, "")
			checkCollapsed()
			h.width = 320
			h.frames(5)
			shot("narrow")
			if voice.bodySize.Y != plain.page.rows[1].bodySize.Y || voice.audio.width <= 0 {
				t.Fatal("narrow voice message lost its waveform or gained an extra line")
			}
			video := semanticsOf(&h.router).control(t, semantic.Button, "Video message").Desc.Bounds
			for _, node := range semanticsOf(&h.router).controls(semantic.Button, localization.For("en").T("history.transcript_show")) {
				if b := node.Desc.Bounds; b.Size() == roundButton {
					if b.Min.X < 0 || b.Max.X > h.width || (round.shown.Outgoing && b.Max.X > video.Min.X) || (!round.shown.Outgoing && b.Min.X < video.Max.X) {
						t.Fatalf("misplaced video transcript button %v beside %v", b, video)
					}
				}
			}
			search := chatSearch{results: h.page.messages[:1]}
			search.show(h.page, 0)
			h.frames(5)
			if !voice.transcript.expanded {
				t.Fatal("search hit stayed collapsed")
			}
		}
	})
}

func saveTranscriptFrame(t *testing.T, h *menuHarness, name string) {
	t.Helper()
	if dir := os.Getenv("TRANSCRIPT_PNG_DIR"); dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		size := image.Pt(h.width, 700)
		win, err := headless.NewWindow(size.X, size.Y)
		if err != nil {
			t.Fatal(err)
		}
		defer win.Release()
		saveInfoFrame(t, win, h.ops, size, filepath.Join(dir, name+".png"))
	}
}
