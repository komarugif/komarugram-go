// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"sync"
	"testing"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/io/semantic"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type speechStore struct {
	*menuStore
	mu             sync.Mutex
	state          model.Transcription
	calls, ratings int
	good           bool
	fail           bool
}

func (s *speechStore) Transcription(model.Message) model.Transcription {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *speechStore) TranscribeAudio(context.Context, model.Message) (model.Transcription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.fail {
		return s.state, model.ErrTranscriptionFailed
	}
	s.state.ID = 42
	s.state.Pending = true
	s.state.Result = &model.Transcript{Text: "Meet me"}
	return s.state, nil
}

func (s *speechStore) RateTranscription(_ context.Context, _ model.Message, id int64, good bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != 42 || s.state.Pending {
		return model.ErrTranscriptionUnavailable
	}
	s.ratings++
	s.state.Rated, s.good = true, good
	return nil
}

func speechHarness(t *testing.T, round bool) (*menuHarness, *speechStore) {
	t.Helper()
	s := &speechStore{state: model.Transcription{Available: true}}
	h := newMenuHarnessOn(t, func(_ *menuStore, messages []model.Message) {
		m := &messages[0]
		m.Kind, m.Text = model.MessageVoice, ""
		m.Media = &model.MessageMedia{ID: "voice", MIMEType: "audio/ogg", Duration: 12 * time.Second, Waveform: []byte{2, 18, 42, 23, 71, 104, 181, 37}}
		if round {
			m.Kind = model.MessageRound
			m.Media = &model.MessageMedia{ID: "round", MIMEType: "video/mp4", Duration: 4 * time.Second, Width: 240, Height: 240}
		}
	}, func(base *menuStore) model.ConversationStore { s.menuStore = base; return s })
	h.page.audioList = func() []model.Message { return h.page.messages }
	h.dark, h.width = !round, 360
	h.frames(4)
	return h, s
}

// Click both forms of the button through the input router. Incoming
// updates must never reopen a closed row or leak into the caption.
func TestServerTranscriptRow(t *testing.T) {
	renderingWith(t, "TRANSCRIPT_PNG_DIR", func(t *testing.T) {
		for _, kind := range []string{"voice", "round"} {
			h, s := speechHarness(t, kind == "round")
			r := h.page.rows[1]
			height := r.bodySize.Y
			l := localization.For("en")
			click := func(key, frame string) {
				t.Helper()
				pos := center(semanticsOf(&h.router).control(t, semantic.Button, l.T("history.transcript_"+key)).Desc.Bounds)
				h.hover(pos)
				h.frames(14)
				if frame != "" {
					saveTranscriptFrame(t, h, "server-"+kind+"-"+frame)
				}
				h.press(pointer.ButtonPrimary, pos)
				h.frames(4)
			}
			click("request", "ready")
			waitFor(t, "partial transcript", h.frame, func() bool { return r.transcript.state.Pending && r.transcript.starting == nil })
			if !r.transcript.expanded || r.transcript.canRate() || r.transcript.state.Result.Text != "Meet me" {
				t.Fatal("missing or rateable partial result")
			}
			click("hide", "pending")
			s.mu.Lock()
			s.state.Pending = false
			tr := &model.Transcript{Text: "Meet me by the fountain at half past six."}
			if kind == "voice" {
				tr.Stamps = []model.TranscriptStamp{{Offset: 0}, {Offset: 15, TimeMS: 3000}, {Offset: 24, TimeMS: 5000}}
			}
			s.state.Result = tr
			s.mu.Unlock()
			h.frames(4)
			if r.transcript.expanded || r.bodySize.Y != height {
				t.Fatal("an update reopened the transcript")
			}
			click("show", "")
			if !r.transcript.canRate() || r.shown.Text != "" || r.shown.Transcript != nil {
				t.Fatal("result not rateable or put in the message")
			}
			if kind == "voice" {
				a, m := h.page.audio, h.page.messages[0]
				sound := silenceOf(m.Media.Duration)
				sound.pos = sound.samples / 3
				a.key, a.msg, a.page, a.list = m.Key, m, h.page, h.page.chat
				a.playback, a.samples = &silentPlayback{src: sound, playing: true}, sound.samples
				h.frames(4)
				saveTranscriptFrame(t, h, "server-playing")
				a.stop()
				h.frames(6)
			}
			rating := "good"
			if kind == "round" {
				rating = "bad"
			}
			click(rating, "result")
			waitFor(t, "transcript rating", h.frame, func() bool { return r.transcript.state.Rated })
			if r.transcript.canRate() {
				t.Fatal("asked for another rating")
			}
			s.mu.Lock()
			calls, votes, good := s.calls, s.ratings, s.good
			s.mu.Unlock()
			if calls != 1 || votes != 1 || good != (kind == "voice") {
				t.Fatalf("requests %d ratings %d good %v", calls, votes, good)
			}
		}
	})
}

func TestServerTranscriptLockAndRetry(t *testing.T) {
	h, s := speechHarness(t, false)
	view := h.page.rows[1].transcript
	s.state.Trial = true
	h.frame()
	click := func(key string) {
		h.press(pointer.ButtonPrimary, hoverLabel(t, &h.router, localization.For("en").T("history.transcript_"+key)))
		h.frame()
	}
	click("limit")
	if view.expanded || s.calls != 0 {
		t.Fatal("sent a locked request")
	}
	s.state.Trial, s.fail = false, true
	h.frame()
	click("request")
	waitFor(t, "failed request", h.frame, func() bool { return view.starting == nil })
	if view.expanded || s.calls != 1 {
		t.Fatal("request did not return to the retry state")
	}
	s.fail = false
	click("request")
	waitFor(t, "retry", h.frame, func() bool { return view.starting == nil && view.state.Pending })
	if !view.expanded || s.calls != 2 {
		t.Fatal("wrong number of attempts")
	}
}

func TestTranscriptWord(t *testing.T) {
	tr := &model.Transcript{Text: "😀  мир!", Stamps: []model.TranscriptStamp{{Offset: 0, TimeMS: 200}, {Offset: 6, TimeMS: 1200}}}
	for _, c := range []struct{ ms, from, to int }{{0, 0, 0}, {200, 0, 1}, {1199, 0, 1}, {1200, 3, 7}, {2000, 3, 7}} {
		a, b := transcriptWord(tr, time.Duration(c.ms)*time.Millisecond)
		if a != c.from || b != c.to {
			t.Fatalf("at %dms got [%d,%d), want [%d,%d)", c.ms, a, b, c.from, c.to)
		}
	}
}
