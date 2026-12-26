// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"strings"

	"komarugram/internal/messenger/model"
)

// setLast shows the last of messages, the chat's history, as the chat's
// last message, or clears it when there are none. The preview is made of
// the message as a whole, as Telegram's store makes it: nothing of the one
// before stays, its formatting least of all, whose offsets are into the
// text it had. s.mu must be held.
func (s *Store) setLast(chat int64, messages []model.Message) {
	for i := range s.chats {
		c := &s.chats[i]
		if c.ID != chat {
			continue
		}
		if len(messages) == 0 {
			// The time keeps the chat's place in the list.
			c.Last = model.Preview{}
			continue
		}
		c.Last, c.LastTime = lastPreview(messages, c.Kind == model.KindGroup), messages[len(messages)-1].Date
	}
}

// lastPreview is what a list shows of the last of messages, with the
// messages of its album before it, and who wrote it in a group.
func lastPreview(messages []model.Message, group bool) model.Preview {
	last := messages[len(messages)-1]
	p := messagePreview(last, group)
	if last.GroupedID == 0 || last.Kind == model.MessageService {
		return p
	}
	start := len(messages) - 1
	for start > 0 && messages[start-1].GroupedID == last.GroupedID {
		start--
	}
	a := &model.PreviewAlbum{ID: last.GroupedID, Last: last.Key.MessageID}
	p.Text, p.Entities, p.Thumbs = "", nil, nil
	for _, m := range messages[start:] {
		switch m.Kind {
		case model.MessagePhoto:
			a.Photos++
		case model.MessageVideo, model.MessageGIF, model.MessageRound:
			a.Videos++
		case model.MessageMusic, model.MessageVoice:
			a.Audios++
		default:
			a.Files++
		}
		item := messagePreview(m, group)
		if len(p.Thumbs) < 3 {
			p.Thumbs = append(p.Thumbs, item.Thumbs...)
		}
		if item.Text != "" {
			a.Captions++
			if a.Captions == 1 {
				p.Text, p.Entities, a.Caption = item.Text, item.Entities, m.Key.MessageID
			}
		}
	}
	p.Album = a
	return p
}

// messagePreview is what a list shows of m alone, as tgstore's
// messagePreview makes it of a message from Telegram.
func messagePreview(m model.Message, group bool) model.Preview {
	if m.Kind == model.MessageService {
		if m.Service == nil {
			return model.Preview{Media: "preview.service", ID: m.Key.MessageID, Sent: m.Outgoing}
		}
		return model.Preview{Service: &m, ID: m.Key.MessageID, Sent: m.Outgoing}
	}
	p := model.Preview{Media: m.PreviewMediaKey(), ID: m.Key.MessageID, Sent: m.Outgoing, Sending: m.Sending, Forwarded: !m.ForwardDate.IsZero()}
	if m.Kind == model.MessageSticker && m.Media != nil {
		p.Emoji = m.Media.Emoji
	}
	p.Text, p.Entities = model.PreviewText(m.Text, m.Entities)
	if t, ok := m.PreviewThumbnail(); ok {
		p.Thumbs = []model.PreviewThumb{t}
	}
	switch {
	case m.Poll != nil:
		p.Title = strings.Join(strings.Fields(m.Poll.Question), " ")
	case m.Todo != nil:
		p.Title = strings.Join(strings.Fields(m.Todo.Title), " ")
	}
	if group && !m.Outgoing {
		p.Sender = m.SenderName
	}
	if group {
		p.Outgoing = m.Outgoing
	}
	return p
}
