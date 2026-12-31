// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"strconv"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

var _ model.Transcriber = (*Store)(nil)

// Requests are shared by all windows of this account, including a forum
// topic and the same recording in its parent chat. They never modify the
// sender's message, an edit snapshot or the chat list.
type transcriptions struct {
	entries      map[model.MessageKey]*speechEntry
	weekly, left int
	reserved     bool
	maxDuration  time.Duration
	reset        time.Time
}

type speechEntry struct {
	state model.Transcription
	media string
	round bool
	// An update can beat the RPC result which tells us its ID.
	early   map[int64]*tg.UpdateTranscribedAudio
	updated time.Time
}

// Keep the quota across launches, but never put the recognized speech
// in the cache of messages or let the UI wait for database reads.
const trialBalanceKey = "transcription-trial"

type trialBalance struct {
	Left  int
	Reset time.Time
}

func (s *Store) restoreTrialBalance(ctx context.Context) {
	cache := s.Cache()
	if cache == nil {
		return
	}
	var saved trialBalance
	if found, err := cache.Get(ctx, trialBalanceKey, &saved); err == nil && found && saved.Reset.After(time.Now()) {
		s.mu.Lock()
		if s.speech.reset.IsZero() {
			s.speech.left, s.speech.reset = max(0, saved.Left), saved.Reset
		}
		s.mu.Unlock()
	}
}

func (t *transcriptions) configure(config map[string]any, now time.Time) {
	number := func(key string, fallback int) int {
		if v, ok := config[key].(float64); ok && v >= 0 && v <= 1<<31-1 {
			return int(v)
		}
		return fallback
	}
	t.maxDuration = time.Duration(number("transcribe_audio_trial_duration_max", 300)) * time.Second
	weekly := number("transcribe_audio_trial_weekly_number", 0)
	until := time.Unix(int64(number("transcribe_audio_trial_cooldown_until", 0)), 0)
	// Some configs only announce a cooldown. Once it ends, Telegram
	// can tell us the actual balance on the next explicit request.
	if weekly == 0 && until.Unix() > 0 {
		weekly = -1
	}
	// Reconnecting must not replenish the server's last reported quota.
	switch {
	case until.After(now) && !until.Equal(t.reset):
		t.reset, t.left = until, 0
	case t.reset.After(now):
		if weekly > 0 {
			t.left = min(t.left, weekly)
		}
	default:
		t.reset, t.left = time.Time{}, weekly
	}
	t.weekly = weekly
}

func (s *Store) speechPeer(m model.Message) (model.MessageKey, peerRecord, *tg.Client) {
	if !m.CanTranscribe() {
		return model.MessageKey{}, peerRecord{}, nil
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if m.Key.AccountID != "" && m.Key.AccountID != c.account {
		return model.MessageKey{}, peerRecord{}, nil
	}
	m.Key.ChatID, _ = c.threadChat(m.Key.ChatID)
	m.Key.AccountID = c.account
	if c.deletedByRange(m) || c.deleted[m.Key] || m.Key.ChatID > -1000000000000 && c.globalDeleted[int(m.Key.MessageID)] {
		return model.MessageKey{}, peerRecord{}, nil
	}
	return m.Key, c.peers[m.Key.ChatID], c.api
}

// speechState is called with s.mu held. An existing result can be read
// even offline and after the last free request has been spent.
func (s *Store) speechState(key model.MessageKey, peer peerRecord, m model.Message, now time.Time) (model.Transcription, error) {
	t := &s.speech
	if key.ChatID == 0 || peer.ID == 0 {
		return model.Transcription{}, model.ErrTranscriptionUnavailable
	}
	if e := t.entries[key]; e != nil && e.media == m.Media.ID && e.round == (m.Kind == model.MessageRound) {
		if !e.state.Pending || e.state.Deadline.After(now) {
			return e.state, nil
		}
	}
	level := model.DefaultBoostLevels(true).Transcription
	if s.boosts != nil {
		level = s.boosts.group.Transcription
	}
	if s.premium.Active || s.me.Premium {
		return model.Transcription{Available: true}, nil
	}
	boosted := peer.Rights.Megagroup && peer.Rights.BoostLevel >= level
	state := model.Transcription{Trial: true, Remaining: t.left, ResetAt: t.reset}
	if !t.reset.IsZero() && !t.reset.After(now) {
		state.Remaining, state.ResetAt = t.weekly, time.Time{}
	}
	if !boosted && t.weekly == 0 && state.ResetAt.IsZero() {
		return state, model.ErrTranscriptionPremium
	}
	if t.maxDuration > 0 && m.Media.Duration > t.maxDuration {
		return state, model.ErrTranscriptionLong
	}
	if boosted {
		return model.Transcription{Available: true}, nil
	}
	state.Available = true
	if state.Remaining == 0 {
		return state, model.ErrTranscriptionLimit
	}
	if t.reserved {
		// Serialize limited requests so late replies cannot raise the quota.
		return state, model.ErrTranscriptionBusy
	}
	return state, nil
}

func (s *Store) Transcription(m model.Message) model.Transcription {
	key, peer, _ := s.speechPeer(m)
	s.mu.RLock()
	defer s.mu.RUnlock()
	state, _ := s.speechState(key, peer, m, time.Now())
	return state
}

const speechTimeout = 2 * time.Minute

func (t *transcriptions) remember(key model.MessageKey, entry *speechEntry) bool {
	if t.entries == nil {
		t.entries = make(map[model.MessageKey]*speechEntry)
	}
	// Bound the text kept by an account running for days.
	if len(t.entries) >= 256 && t.entries[key] == nil {
		var oldest model.MessageKey
		for k, e := range t.entries {
			if e.state.Rating || e.state.Pending && e.state.Deadline.After(entry.updated) {
				continue
			}
			if other := t.entries[oldest]; other == nil || e.updated.Before(other.updated) {
				oldest = k
			}
		}
		if t.entries[oldest] == nil {
			return false
		}
		delete(t.entries, oldest)
	}
	t.entries[key] = entry
	return true
}

func (s *Store) TranscribeAudio(ctx context.Context, m model.Message) (model.Transcription, error) {
	key, peer, api := s.speechPeer(m)
	now := time.Now()
	s.mu.Lock()
	state, err := s.speechState(key, peer, m, now)
	if err != nil || state.Pending || state.Result != nil {
		s.mu.Unlock()
		return state, err
	}
	if api == nil {
		s.mu.Unlock()
		return state, model.ErrNotConnected
	}
	e := &speechEntry{media: m.Media.ID, round: m.Kind == model.MessageRound, state: state, updated: now}
	t := &s.speech
	if !t.remember(key, e) {
		s.mu.Unlock()
		return state, model.ErrTranscriptionBusy
	}
	e.state.Pending, e.state.Deadline = true, now.Add(speechTimeout)
	if state.Trial {
		t.reserved = true
	}
	s.mu.Unlock()
	s.changed()

	res, err := api.MessagesTranscribeAudio(ctx, &tg.MessagesTranscribeAudioRequest{Peer: peer.input(), MsgID: int(key.MessageID)})
	var rated bool
	if err == nil {
		if cache := s.Cache(); cache != nil {
			_, _ = cache.Get(ctx, speechRatingKey(res.TranscriptionID), &rated)
		}
	}
	var saveBalance bool
	s.mu.Lock()
	defer func() {
		balance := trialBalance{Left: t.left, Reset: t.reset}
		s.mu.Unlock()
		if state.Trial {
			if saveBalance {
				if cache := s.Cache(); cache != nil {
					_ = cache.Put(ctx, trialBalanceKey, balance)
				}
			}
			s.mu.Lock()
			t.reserved = false
			s.mu.Unlock()
		}
		s.changed()
	}()
	if err != nil {
		if t.entries[key] == e {
			delete(t.entries, key)
		}
		if wait, ok := tgerr.AsFloodWait(err); ok && wait > 0 && state.Trial {
			t.left, t.reset = 0, time.Now().Add(wait)
			saveBalance = true
			state.Remaining, state.ResetAt = t.left, t.reset
			return state, model.ErrTranscriptionLimit
		}
		return state, speechError(err)
	}
	if state.Trial {
		// The two fields share a flag. A result without them does
		// not report a charge, so do not spend a trial locally.
		left, charged := res.GetTrialRemainsNum()
		e.state.Trial = charged
		if charged {
			t.left = max(0, left)
			t.reset = time.Time{}
			if res.TrialRemainsUntilDate > 0 {
				t.reset = time.Unix(int64(res.TrialRemainsUntilDate), 0)
			}
			saveBalance = true
			e.state.Remaining, e.state.ResetAt = t.left, t.reset
		}
	}
	e.state.ID, e.state.Rated = res.TranscriptionID, rated
	e.replace(res.Text, res.Timestamps, res.Pending)
	if u := e.early[e.state.ID]; u != nil && e.state.Pending {
		e.replace(u.Text, u.Timestamps, u.Pending)
	}
	e.early = nil
	return e.state, nil
}

func (e *speechEntry) replace(text string, stamps []tg.TranscriptionTimestamp, pending bool) {
	e.updated = time.Now()
	e.state.Result = transcript(text, e.round, stamps)
	e.state.Pending = pending
	e.state.Deadline = time.Time{}
	if pending {
		e.state.Deadline = e.updated.Add(speechTimeout)
	}
}

func (s *Store) applyTranscription(u *tg.UpdateTranscribedAudio) {
	c := s.history
	c.mu.Lock()
	key := model.MessageKey{AccountID: c.account, ChatID: peerID(u.Peer), MessageID: model.MessageID(u.MsgID)}
	c.mu.Unlock()
	s.mu.Lock()
	e := s.speech.entries[key]
	if e == nil || !e.state.Pending || u.TranscriptionID == 0 {
		s.mu.Unlock()
		return
	}
	if e.state.ID == 0 {
		if e.early == nil {
			e.early = make(map[int64]*tg.UpdateTranscribedAudio)
		}
		// A late update from a timed-out attempt can arrive during a retry.
		if old := e.early[u.TranscriptionID]; old == nil && len(e.early) < 4 || old != nil && old.Pending {
			e.early[u.TranscriptionID] = u
		}
		s.mu.Unlock()
		return
	}
	if e.state.ID != u.TranscriptionID {
		s.mu.Unlock()
		return
	}
	e.replace(u.Text, u.Timestamps, u.Pending)
	s.mu.Unlock()
	s.changed()
}

func speechRatingKey(id int64) string {
	return "transcription-rated/" + strconv.FormatInt(id, 10)
}

func (s *Store) RateTranscription(ctx context.Context, m model.Message, id int64, good bool) error {
	key, peer, api := s.speechPeer(m)
	if key.ChatID == 0 || peer.ID == 0 || id == 0 {
		return model.ErrTranscriptionUnavailable
	}
	if api == nil {
		return model.ErrNotConnected
	}
	s.mu.Lock()
	e := s.speech.entries[key]
	if e == nil || e.media != m.Media.ID || e.state.ID != id || e.state.Pending || e.state.Result == nil || e.state.Result.Text == "" || e.state.Rated || e.state.Rating {
		s.mu.Unlock()
		return model.ErrTranscriptionUnavailable
	}
	e.state.Rating = true
	s.mu.Unlock()
	s.changed()
	ok, err := api.MessagesRateTranscribedAudio(ctx, &tg.MessagesRateTranscribedAudioRequest{Peer: peer.input(), MsgID: int(key.MessageID), TranscriptionID: id, Good: good})
	if ok && err == nil {
		if cache := s.Cache(); cache != nil {
			_ = cache.Put(ctx, speechRatingKey(id), true)
		}
	}
	s.mu.Lock()
	e.state.Rated, e.state.Rating = ok && err == nil, false
	s.mu.Unlock()
	s.changed()
	if err != nil {
		return speechError(err)
	}
	if !ok {
		return model.ErrTranscriptionFailed
	}
	return nil
}

func speechError(err error) error {
	switch {
	case tgerr.Is(err, "MSG_ID_INVALID", "MESSAGE_ID_INVALID", "MSG_VOICE_MISSING", "PEER_ID_INVALID"):
		return model.ErrTranscriptionUnavailable
	case tgerr.Is(err, "MSG_VOICE_TOO_LONG"):
		return model.ErrTranscriptionLong
	case tgerr.Is(err, "PREMIUM_ACCOUNT_REQUIRED"):
		return model.ErrTranscriptionPremium
	}
	return model.ErrTranscriptionFailed
}
