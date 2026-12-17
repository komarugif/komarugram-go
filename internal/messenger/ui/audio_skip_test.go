// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"testing"

	"komarugram/internal/messenger/model"
)

// The MIME type passes the queue's initial filter, but the file is
// actually MP3 and the Opus decoder rejects it when opened.
func TestAudioSkipsUnsupportedInQueue(t *testing.T) {
	for _, mode := range []string{"automatic", "next", "previous", "pick", "voice", "repeat-one", "shuffle-repeat"} {
		t.Run(mode, func(t *testing.T) {
			p, played, find := audioHarnessPage(t)
			first := find("demo/music")
			if mode == "voice" {
				first = find("demo/voice")
			}
			bad, last := first, first
			bad.Key.MessageID++
			last.Key.MessageID += 2
			bad.Media = &model.MessageMedia{ID: "demo/music", MIMEType: "audio/ogg"}
			p.audioList = func() []model.Message { return []model.Message{first, bad, last} }
			start, want := first, last
			if mode == "previous" {
				start, want = last, first
			}
			v := p.audio
			v.toggle(p, start, -1)
			waitAudio(t, "first track", func() bool { return v.state(start).playing })
			switch mode {
			case "automatic", "voice":
				played(0).end()
			case "previous":
				v.skip(-1)
			case "next":
				v.skip(1)
			case "pick":
				q, _, _, _ := v.queueView()
				v.playQueued(q, bad.Key)
			case "repeat-one", "shuffle-repeat":
				q, _, _, _ := v.queueView()
				v.changeQueue(q, func(q *musicQueue, _ model.MessageKey) {
					q.repeat = repeatOne
					if mode == "shuffle-repeat" {
						q.repeat, q.shuffle = repeatAll, true
						q.remaining = []model.MessageKey{last.Key, bad.Key}
					}
				})
				v.skip(1)
			}
			waitAudio(t, "playable track after the bad file", func() bool {
				if external, _ := v.takeExternal(); external != nil {
					t.Fatal("queue asked to open an external player")
				}
				return v.state(want).playing
			})
		})
	}
}

type badLastSong struct{ *pagedAudioStore }

func (s badLastSong) History(chat int64) model.History {
	h := s.pagedAudioStore.History(chat)
	bad := s.item(11)
	bad.Media = &model.MessageMedia{ID: "demo/music", MIMEType: "audio/ogg"}
	h.Messages = append(h.Messages, bad)
	return h
}

func TestAudioUnsupportedAtPageBoundary(t *testing.T) {
	p, _, find := audioHarnessPage(t)
	s := badLastSong{&pagedAudioStore{ConversationStore: p.source, track: find("demo/music"), kind: model.SharedMusic, gate: make(chan struct{})}}
	p.source, p.chat = s, s.track.Key.ChatID
	v := p.audio
	v.toggle(p, s.item(10), -1)
	waitAudio(t, "song before the page boundary", func() bool { return v.state(s.item(10)).playing })
	v.skip(1)
	waitAudio(t, "unsupported last song waiting for the next page", func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		return v.pages != nil && v.pages.ready != nil
	})
	close(s.gate)
	waitAudio(t, "first song of the next page", func() bool { return v.state(s.item(12)).playing })
	v.skip(-1)
	waitAudio(t, "return past the rejected song", func() bool { return v.state(s.item(10)).playing })
	if external, _ := v.takeExternal(); external != nil {
		t.Fatal("external player requested at page boundary")
	}
}

func TestAudioUnsupportedVoiceMetadata(t *testing.T) {
	first, bad, last := voiceItem(6), voiceItem(7), voiceItem(8)
	bad.Media.MIMEType = "audio/unknown"
	list := []model.Message{first, bad, last}
	if next, ok := neighborAudio(list, first, 1); !ok || next.Key != last.Key {
		t.Fatal("unsupported voice hid the next round video")
	}
	if prev, ok := neighborAudio(list, last, -1); !ok || prev.Key != first.Key {
		t.Fatal("unsupported voice hid the previous voice message")
	}
}
