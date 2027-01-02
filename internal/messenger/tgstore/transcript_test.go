// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"slices"
	"testing"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func TestAttachedTranscript(t *testing.T) {
	doc := &tg.Document{ID: 1, Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeAudio{Voice: true}}}
	media := &tg.MessageMediaDocument{Document: doc, Voice: true}
	raw := &tg.Message{ID: 4, PeerID: &tg.PeerUser{UserID: 5}, Out: true,
		Media: media, Message: "я😀 hi", Transcribed: true,
		Entities: []tg.MessageEntityClass{&tg.MessageEntityBold{Length: 1}},
		TranscriptionTimestamps: []tg.TranscriptionTimestamp{
			{Offset: -1}, {TimeMs: -1}, {Offset: 0}, {Offset: 2, TimeMs: 200},
			{Offset: 1, TimeMs: 300}, {Offset: 3, TimeMs: 150}, {Offset: 6, TimeMs: 300},
			{Offset: 4, TimeMs: 200},
		}}
	s := testStore(t)
	ctx := t.Context()
	if _, err := s.ingest(ctx, []tg.MessageClass{raw}, false, 0); err != nil {
		t.Fatal(err)
	}
	msg, ok, err := s.Cache().Message(ctx, 5, 4)
	if err != nil || !ok || msg.Transcript == nil || msg.Transcript.Text != raw.Message || msg.Text != "" || len(msg.Entities) != 0 {
		t.Fatalf("cached voice %+v, %v", msg, err)
	}
	want := []model.TranscriptStamp{{Offset: 0}, {Offset: 2, TimeMS: 200}, {Offset: 7, TimeMS: 200}}
	if !slices.Equal(msg.Transcript.Stamps, want) {
		t.Fatalf("stamps: %v", msg.Transcript.Stamps)
	}
	if p, _ := preview(raw); p.Text != "" || p.Title != raw.Message || p.Media != "preview.voice" || messagePreview(msg, false).Text != "" || model.Editable(msg, model.KindSaved, time.Now(), 0) {
		t.Fatalf("transcript offered as caption: %+v", p)
	}
	checkCaption := func() {
		t.Helper()
		m, _ := convertMessage("a", raw, nil)
		if m.Transcript != nil || m.Text != raw.Message || len(m.Entities) != 1 {
			t.Fatalf("lost caption: %+v", m)
		}
	}
	raw.Transcribed = false
	checkCaption()
	raw.Transcribed = true
	media.TTLSeconds = 10
	checkCaption()
	media.TTLSeconds, media.Voice = 0, false
	checkCaption()
	media.Round = true
	doc.Attributes = []tg.DocumentAttributeClass{&tg.DocumentAttributeVideo{RoundMessage: true}}
	round, _ := convertMessage("a", raw, nil)
	if round.Transcript == nil || round.Transcript.Text != raw.Message || round.Text != "" || len(round.Transcript.Stamps) != 0 {
		t.Fatalf("round: %+v", round)
	}
}

func TestEphemeralAndInlineTranscripts(t *testing.T) {
	s := testStore(t)
	s.me.ID = 9
	s.history.histories[superChat(33)] = &model.History{}
	doc := &tg.Document{ID: 10, Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeAudio{Voice: true}}}
	d := privateUpdate(3, "hello")
	d.Transcribed, d.Media = true, &tg.MessageMediaDocument{Document: doc, Voice: true}
	d.TranscriptionTimestamps = []tg.TranscriptionTimestamp{{Offset: 0}}
	s.applyEphemeral(d, false)
	msgs := s.History(superChat(33)).Messages
	if len(msgs) != 1 || msgs[0].Transcript == nil || len(msgs[0].Transcript.Stamps) != 1 || msgs[0].Text != "" {
		t.Fatalf("ephemeral: %+v", msgs)
	}
	result := &tg.BotInlineMediaResult{Type: "voice", Transcribed: true, TranscriptionTimestamps: d.TranscriptionTimestamps, SendMessage: &tg.BotInlineMessageMediaAuto{Message: d.Message}}
	result.SetDocument(doc)
	var media []*model.MessageMedia
	inline, ok := inlineResult("a", result, 0, nil, map[string]fileLocation{}, &media)
	if !ok || inline.Message.Transcript == nil || inline.Message.Transcript.Text != d.Message || inline.Message.Text != "" {
		t.Fatalf("inline: %+v", inline.Message)
	}
}
