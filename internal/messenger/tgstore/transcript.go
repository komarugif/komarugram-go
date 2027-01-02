// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"unicode/utf16"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// Telegram reuses message.message for attached transcripts. Check the
// envelope before interpreting it, including in the raw dialog preview.
func savedTranscript(m *tg.Message) bool {
	if !m.Transcribed || m.Message == "" {
		return false
	}
	d, ok := m.Media.(*tg.MessageMediaDocument)
	if !ok || !(d.Voice || d.Round) || d.TTLSeconds != 0 {
		return false
	}
	_, timed := d.GetTTLSeconds()
	_, document := d.Document.(*tg.Document)
	return document && !timed
}

func attachTranscript(m *model.Message, round bool, stamps []tg.TranscriptionTimestamp) {
	m.Transcript = transcript(m.Text, round, stamps)
	m.Text, m.Entities = "", nil
}

func transcript(text string, round bool, stamps []tg.TranscriptionTimestamp) *model.Transcript {
	tr := &model.Transcript{Text: text}
	if round || len(stamps) == 0 {
		return tr
	}
	// Telegram counts UTF-16 code units. Both halves of a surrogate
	// pair point at the beginning of the same UTF-8 character.
	var offsets []int
	for i, r := range tr.Text {
		offsets = append(offsets, i)
		if utf16.RuneLen(r) == 2 {
			offsets = append(offsets, i)
		}
	}
	last, ms := -1, 0
	for _, stamp := range stamps {
		if stamp.Offset < 0 || stamp.Offset >= len(offsets) || stamp.TimeMs < ms {
			continue
		}
		pos := offsets[stamp.Offset]
		if pos <= last {
			continue
		}
		last, ms = pos, stamp.TimeMs
		tr.Stamps = append(tr.Stamps, model.TranscriptStamp{Offset: pos, TimeMS: ms})
	}
	return tr
}
