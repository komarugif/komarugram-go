// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"komarugram/internal/messenger/model"
)

// Only the playing message is in history. Pages on either side are
// small to exercise a second request as playback approaches an edge.
type pagedAudioStore struct {
	model.ConversationStore
	track model.Message
	kind  model.SharedKind
	gate  chan struct{}
	round model.Message
	away  atomic.Bool
}

func (s *pagedAudioStore) item(id model.MessageID) model.Message {
	m := s.track
	if id == 11 && s.round.Media != nil {
		m = s.round
	}
	m.Key.MessageID = id
	return m
}

func (s *pagedAudioStore) History(chat int64) model.History {
	if s.away.Load() {
		return model.History{Revision: 2, Messages: []model.Message{s.item(101)}}
	}
	return model.History{Revision: 1, Messages: []model.Message{s.item(10)}, HasOlder: true, HasNewer: true}
}

func (s *pagedAudioStore) HistorySince(chat int64, rev uint64) (model.History, bool) {
	h := s.History(chat)
	return h, h.Revision != rev
}

func (s *pagedAudioStore) ChatAudio(ctx context.Context, chat int64, kind model.SharedKind, anchor model.MessageID, dir, limit int) (model.SharedPage, error) {
	if kind != s.kind || chat != s.track.Key.ChatID {
		return model.SharedPage{}, errors.New("wrong audio index")
	}
	if dir > 0 && s.gate != nil {
		select {
		case <-ctx.Done():
			return model.SharedPage{}, ctx.Err()
		case <-s.gate:
		}
	}
	page := model.SharedPage{}
	for i := anchor + model.MessageID(dir); i >= 1 && i <= 20; i += model.MessageID(dir) {
		page.Next = i
		page.Messages = append(page.Messages, s.item(i))
		if len(page.Messages) == 5 {
			page.More = i > 1 && i < 20
			break
		}
	}
	return page, nil
}

func TestAudioPagesBeyondHistory(t *testing.T) {
	for _, kind := range []model.SharedKind{model.SharedVoice, model.SharedMusic} {
		t.Run(string(kind), func(t *testing.T) {
			p, played, find := audioHarnessPage(t)
			m := find("demo/voice")
			if kind == model.SharedMusic {
				m = find("demo/music")
			}
			s := &pagedAudioStore{ConversationStore: p.source, track: m, kind: kind, gate: make(chan struct{})}
			p.source, p.chat = s, m.Key.ChatID
			v := p.audio
			v.toggle(p, s.item(10), -1)
			waitAudio(t, "older tracks", func() bool { before, _ := v.around(); return before && v.state(s.item(10)).playing })
			// A natural end while the next page is still in flight.
			played(0).end()
			v.advance(s.item(10), played(0))
			if !v.state(s.item(10)).active {
				t.Fatal("stopped at the end of the history window")
			}
			s.away.Store(true)
			v.around()
			close(s.gate)
			waitAudio(t, "next track outside history", func() bool { return v.state(s.item(11)).playing })
			for i := model.MessageID(12); i <= 16; i++ {
				waitAudio(t, "next page", func() bool { _, after := v.around(); return after })
				v.skip(1)
				waitAudio(t, "manual next", func() bool { return v.state(s.item(i)).playing })
			}
			v.skip(-1)
			waitAudio(t, "manual previous", func() bool { return v.state(s.item(15)).playing })
			if kind == model.SharedMusic {
				_, tracks, _, _ := v.queueView()
				if len(tracks) == 0 || tracks[0].Key.MessageID >= 10 || tracks[len(tracks)-1].Key.MessageID != 20 {
					t.Fatalf("unexpected music queue of %d tracks", len(tracks))
				}
			}
		})
	}
}

func TestAudioPagesVoiceAndRound(t *testing.T) {
	roundDecoders(t)
	t.Chdir("../../..")
	p, _, find := audioHarnessPage(t)
	s := &pagedAudioStore{ConversationStore: p.source, track: find("demo/voice"), kind: model.SharedVoice, round: find("demo/round")}
	p.source, p.chat = s, s.track.Key.ChatID
	v := p.audio
	v.toggle(p, s.item(10), -1)
	waitAudio(t, "voice before video", func() bool { _, after := v.around(); return after && v.state(s.item(10)).playing })
	v.skip(1)
	waitAudio(t, "video message in voice index", func() bool { return v.state(s.item(11)).playing })
	v.skip(1)
	waitAudio(t, "voice after video", func() bool { return v.state(s.item(12)).playing })
}

func TestAudioPagesFromVoiceSection(t *testing.T) {
	p, _, find := audioHarnessPage(t)
	s := &pagedAudioStore{ConversationStore: p.source, track: find("demo/voice"), kind: model.SharedVoice}
	p.source, p.chat = s, s.track.Key.ChatID
	p.audioList = func() []model.Message { return []model.Message{s.item(10)} }
	p.audioListOrigin = func() musicListOrigin { return musicListOrigin{chat: p.chat, section: model.SharedVoice} }
	v := p.audio
	v.toggle(p, s.item(10), -1)
	waitAudio(t, "voice section neighbors", func() bool { before, after := v.around(); return before && after && v.state(s.item(10)).playing })
	v.skip(1)
	waitAudio(t, "next in newest-first order", func() bool { return v.state(s.item(9)).playing })
}
