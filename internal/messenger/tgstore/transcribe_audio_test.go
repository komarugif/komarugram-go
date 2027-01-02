// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func speechFixture(t *testing.T) (*Store, model.Message) {
	t.Helper()
	s := testStore(t)
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	m := model.Message{Key: model.MessageKey{ChatID: 5, MessageID: 7}, Kind: model.MessageVoice, Media: &model.MessageMedia{ID: "voice", Duration: time.Minute}}
	return s, m
}

func TestTranscriptionUpdatesAndRating(t *testing.T) {
	s, m := speechFixture(t)
	s.premium.Active = true
	ctx := t.Context()
	requests, votes := 0, 0
	update := func(peer int64, msg int, id int64, text string, pending bool) {
		t.Helper()
		u := &tg.UpdateTranscribedAudio{Peer: &tg.PeerUser{UserID: peer}, MsgID: msg, TranscriptionID: id, Text: text, Pending: pending, Timestamps: []tg.TranscriptionTimestamp{{Offset: 0}, {Offset: 2, TimeMs: 300}}}
		if err := s.Handle(ctx, &tg.UpdateShort{Update: u}); err != nil {
			t.Fatal(err)
		}
	}
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.MessagesTranscribeAudioRequest:
			requests++
			if peer := r.Peer.(*tg.InputPeerUser); peer.UserID != 5 || peer.AccessHash != 55 || r.MsgID != 7 {
				t.Fatalf("wrong request %+v", r)
			}
			if !s.Transcription(m).Pending {
				t.Fatal("request not visible during the RPC")
			}
			if duplicate, err := s.TranscribeAudio(ctx, m); err != nil || !duplicate.Pending {
				t.Fatalf("duplicate %+v, %v", duplicate, err)
			}
			update(5, 7, 111, "early", true)
			return &tg.MessagesTranscribedAudio{TranscriptionID: 111, Pending: true, Text: "e"}, nil
		case *tg.MessagesRateTranscribedAudioRequest:
			votes++
			if r.TranscriptionID != 111 || r.MsgID != 7 || r.Peer.(*tg.InputPeerUser).UserID != 5 || r.Good {
				t.Fatalf("wrong vote %+v", r)
			}
			if votes == 1 {
				return &tg.BoolFalse{}, nil
			}
			return &tg.BoolTrue{}, nil
		}
		t.Fatalf("unexpected %T", in)
		return nil, nil
	})
	state, err := s.TranscribeAudio(ctx, m)
	if err != nil || !state.Pending || state.Result.Text != "early" {
		t.Fatalf("early update lost: %+v, %v", state, err)
	}
	if s.RateTranscription(ctx, m, 111, true) == nil {
		t.Fatal("rated a pending result")
	}
	update(6, 7, 111, "wrong peer", false)
	update(5, 8, 111, "wrong message", false)
	update(5, 7, 112, "wrong job", false)
	if s.Transcription(m).Result.Text != "early" {
		t.Fatal("foreign update accepted")
	}
	update(5, 7, 111, "partial", true)
	if s.Transcription(m).Result.Text != "partial" {
		t.Fatal("partial text not replaced")
	}
	update(5, 7, 111, "😀 final", false)
	update(5, 7, 111, "late", true)
	state, err = s.TranscribeAudio(ctx, m)
	if err != nil || state.Pending || state.Result.Text != "😀 final" || requests != 1 || len(state.Result.Stamps) != 2 || state.Result.Stamps[1].Offset != 4 {
		t.Fatalf("final %+v, %v, requests %d", state, err, requests)
	}
	if s.RateTranscription(ctx, m, 222, false) == nil {
		t.Fatal("rated another transcription")
	}
	if s.RateTranscription(ctx, m, 111, false) == nil || s.Transcription(m).Rated {
		t.Fatal("failed rating stuck")
	}
	if err := s.RateTranscription(ctx, m, 111, false); err != nil || !s.Transcription(m).Rated {
		t.Fatalf("rating failed %v", err)
	}
	if s.RateTranscription(ctx, m, 111, false) == nil || votes != 2 {
		t.Fatal("rated twice")
	}
	clear(s.speech.entries)
	if got, err := s.TranscribeAudio(ctx, m); err != nil || !got.Rated {
		t.Fatalf("forgot rating %+v %v", got, err)
	}
}

func TestTranscriptionTrialAndGroup(t *testing.T) {
	s, m := speechFixture(t)
	ctx := t.Context()
	if s.Transcription(m).Available {
		t.Fatal("trial enabled without a config")
	}
	config := map[string]any{"transcribe_audio_trial_weekly_number": float64(2)}
	now := time.Now()
	s.speech.configure(config, now)
	m.Media.Duration = 301 * time.Second
	if _, err := s.TranscribeAudio(ctx, m); err != model.ErrTranscriptionLong {
		t.Fatalf("length check: %v", err)
	}
	m.Media.Duration = time.Minute
	if _, err := s.TranscribeAudio(ctx, m); err != model.ErrNotConnected {
		t.Fatalf("offline: %v", err)
	}
	m.Kind = model.MessageRound
	until := now.Add(24 * time.Hour).Truncate(time.Second)
	calls := 0
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		r := in.(*tg.MessagesTranscribeAudioRequest)
		calls++
		res := &tg.MessagesTranscribedAudio{TranscriptionID: int64(calls), Text: "hello", Timestamps: []tg.TranscriptionTimestamp{{Offset: 0}}}
		if calls <= 2 {
			res.SetTrialRemainsNum(2 - calls)
			res.SetTrialRemainsUntilDate(int(until.Unix()))
		} else if r.Peer.(*tg.InputPeerChannel).ChannelID != 12 {
			t.Fatal("wrong parent")
		}
		return res, nil
	})
	for i := 1; i >= 0; i-- {
		got, err := s.TranscribeAudio(ctx, m)
		if err != nil || !got.Trial || got.Remaining != i || !got.ResetAt.Equal(until) || len(got.Result.Stamps) != 0 {
			t.Fatalf("trial %d: %+v %v", i, got, err)
		}
		s.speech.configure(config, now)
		m.Key.MessageID++
	}
	if _, err := s.TranscribeAudio(ctx, m); err != model.ErrTranscriptionLimit || calls != 2 {
		t.Fatalf("trial over: %v, %d", err, calls)
	}
	m.Key.MessageID--
	if got, err := s.TranscribeAudio(ctx, m); err != nil || got.Result.Text != "hello" || calls != 2 {
		t.Fatal("spent a trial on a cached result")
	}
	m.Key.MessageID++
	s.speech.reset = now.Add(-time.Hour)
	if got := s.Transcription(m); got.Remaining != 2 || !got.ResetAt.IsZero() {
		t.Fatalf("quota did not reset %+v", got)
	}
	config["transcribe_audio_trial_cooldown_until"] = float64(until.Unix())
	s.speech.configure(config, now)
	if got := s.Transcription(m); got.Remaining != 0 || !got.ResetAt.Equal(until) {
		t.Fatalf("cooldown ignored %+v", got)
	}
	ch := &tg.Channel{ID: 12, Megagroup: true, Level: 5}
	s.rememberPeers(nil, []tg.ChatClass{ch})
	chat := peerID(&tg.PeerChannel{ChannelID: 12})
	m.Key.ChatID = threadBase - 1
	s.history.threads = map[int64]*thread{m.Key.ChatID: {group: chat, top: 2}}
	s.boosts = boostConfigFrom(map[string]any{"group_transcribe_level_min": float64(5)})
	if got, err := s.TranscribeAudio(ctx, m); err != nil || got.Trial || calls != 3 {
		t.Fatalf("boosted thread: %+v %v", got, err)
	}
	m.Key.ChatID = chat
	if got := s.Transcription(m); got.ID != 3 {
		t.Fatalf("parent missed result %+v", got)
	}
}

func TestTranscriptionErrorsAndGuards(t *testing.T) {
	s, m := speechFixture(t)
	s.premium.Active = true
	for _, alter := range []func(*model.Message){
		func(m *model.Message) { m.MediaTTL = 30 }, func(m *model.Message) { m.Deleted = true },
		func(m *model.Message) { m.Kind = model.MessageMusic }, func(m *model.Message) { m.Media = nil },
		func(m *model.Message) { m.Key.MessageID = -1 }, func(m *model.Message) { m.Key.AccountID = "another" },
		func(m *model.Message) { m.Transcript = &model.Transcript{Text: "attached"} },
		func(m *model.Message) { m.WelcomeID = 1 }, func(m *model.Message) { m.Sending = true },
	} {
		bad := m
		alter(&bad)
		if s.Transcription(bad).Available {
			t.Fatal("ineligible recording")
		}
		if _, err := s.TranscribeAudio(t.Context(), bad); err != model.ErrTranscriptionUnavailable {
			t.Fatalf("guard: %v", err)
		}
	}
	for code, want := range map[string]error{"MSG_VOICE_TOO_LONG": model.ErrTranscriptionLong, "MSG_ID_INVALID": model.ErrTranscriptionUnavailable, "MSG_VOICE_MISSING": model.ErrTranscriptionUnavailable, "PEER_ID_INVALID": model.ErrTranscriptionUnavailable, "PREMIUM_ACCOUNT_REQUIRED": model.ErrTranscriptionPremium, "TRANSCRIPTION_FAILED": model.ErrTranscriptionFailed} {
		s.history.api = composerAPI(func(bin.Encoder) (bin.Encoder, error) { return nil, tgerr.New(400, code) })
		if _, err := s.TranscribeAudio(t.Context(), m); err != want || s.Transcription(m).Pending {
			t.Fatalf("%s: %v", code, err)
		}
	}
}

func TestTranscriptionCooldownAndTimeout(t *testing.T) {
	s, m := speechFixture(t)
	ctx := t.Context()
	config := map[string]any{"transcribe_audio_trial_weekly_number": float64(3), "transcribe_audio_trial_duration_max": float64(90)}
	s.speech.configure(config, time.Now())
	m.Media.Duration = 91 * time.Second
	if s.Transcription(m).Available {
		t.Fatal("ignored custom duration limit")
	}
	m.Media.Duration = time.Minute
	calls := 0
	s.history.api = composerAPI(func(bin.Encoder) (bin.Encoder, error) {
		calls++
		if calls == 1 {
			return nil, tgerr.New(420, "FLOOD_WAIT_180")
		}
		return &tg.MessagesTranscribedAudio{TranscriptionID: int64(calls), Pending: true}, nil
	})
	got, err := s.TranscribeAudio(ctx, m)
	if err != model.ErrTranscriptionLimit || got.Remaining != 0 || time.Until(got.ResetAt) < time.Minute {
		t.Fatalf("cooldown: %+v %v", got, err)
	}
	s.speech = transcriptions{}
	s.restoreTrialBalance(ctx)
	s.speech.configure(config, time.Now())
	if _, err := s.TranscribeAudio(ctx, m); err != model.ErrTranscriptionLimit || calls != 1 {
		t.Fatalf("forgot cooldown: %v, %d calls", err, calls)
	}
	s.speech.reset = time.Now().Add(-time.Minute)
	if got, err = s.TranscribeAudio(ctx, m); err != nil || !got.Pending || got.Trial || got.Remaining != 3 {
		t.Fatalf("after reset: %+v %v", got, err)
	}
	for _, e := range s.speech.entries {
		e.state.Deadline = time.Now().Add(-time.Minute)
	}
	if s.Transcription(m).Pending || calls != 2 {
		t.Fatal("lost update caused an infinite wait or an automatic retry")
	}
	if got, err = s.TranscribeAudio(ctx, m); err != nil || got.ID != 3 {
		t.Fatalf("explicit retry: %+v %v", got, err)
	}
	s.applyTranscription(&tg.UpdateTranscribedAudio{Peer: &tg.PeerUser{UserID: 5}, MsgID: 7, TranscriptionID: 2, Text: "stale"})
	if !s.Transcription(m).Pending {
		t.Fatal("late update replaced a retry")
	}
}

func TestTranscriptionTrialOnlyCooldown(t *testing.T) {
	s, m := speechFixture(t)
	ctx := t.Context()
	now := time.Now()
	s.speech.configure(map[string]any{
		"transcribe_audio_trial_cooldown_until": float64(now.Add(-time.Hour).Unix()),
	}, now)
	other := m
	other.Key.MessageID++
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		if in.(*tg.MessagesTranscribeAudioRequest).MsgID != int(m.Key.MessageID) {
			t.Fatal("sent a second request before learning the balance")
		}
		if _, err := s.TranscribeAudio(ctx, other); err != model.ErrTranscriptionBusy {
			t.Fatalf("concurrent trial: %v", err)
		}
		res := &tg.MessagesTranscribedAudio{TranscriptionID: 36, Text: "last trial"}
		res.SetTrialRemainsNum(0)
		res.SetTrialRemainsUntilDate(int(now.Add(time.Hour).Unix()))
		return res, nil
	})
	if got, err := s.TranscribeAudio(ctx, m); err != nil || !got.Trial || got.Remaining != 0 {
		t.Fatalf("after cooldown: %+v %v", got, err)
	}
	if _, err := s.TranscribeAudio(ctx, other); err != model.ErrTranscriptionLimit {
		t.Fatalf("ignored trial balance: %v", err)
	}
}
