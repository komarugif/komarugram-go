// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// maxAnnounced is how many messages that come at once are said.
const maxAnnounced = 3

// announceNew has a screen reader say the messages of others that came to
// the end of the history shown since known was its newest.
func (p *chatPage) announceNew(messages []model.Message, known model.MessageID, l localization.Catalog) {
	if !announces || known == 0 {
		return
	}
	for _, text := range p.arrivals(messages, known, l) {
		announce(text)
	}
}

// arrivals words the messages of others after known, the last few of them,
// as a list of chats does, with who wrote them. A spoiler stays covered.
func (p *chatPage) arrivals(messages []model.Message, known model.MessageID, l localization.Catalog) []string {
	first := len(messages)
	for first > 0 && (messages[first-1].Local() || messages[first-1].Key.MessageID > known) {
		first--
	}
	var said []string
	for i := range messages[first:] {
		m := messages[first+i]
		if m.Local() || m.Outgoing {
			continue
		}
		line := model.Preview{ID: m.Key.MessageID}
		if m.Kind == model.MessageService {
			line.Media = "preview.service"
			if m.Service != nil {
				line = model.Preview{ID: m.Key.MessageID, Service: &m}
			}
		} else {
			line.Sender, line.Media = m.SenderName, m.PreviewMediaKey()
			line.Text, _ = model.PreviewText(spokenRuns(model.TextRuns(m.Text, m.Entities), false), nil)
		}
		sender, text := l.Preview(line, p.title, p.kind == model.KindChannel)
		if sender != "" {
			text = sender + ": " + text
		}
		said = append(said, text)
	}
	return said[max(0, len(said)-maxAnnounced):]
}
