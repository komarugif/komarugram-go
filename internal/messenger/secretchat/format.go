// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"encoding/json"
	"unicode/utf16"

	"github.com/gotd/td/tg/e2e"
	"komarugram/internal/messenger/model"
)

// Entity offsets are UTF-16 boundaries, including for non-BMP emoji.
// Formatting has its own row so older clients can still read the text.
func (m *mutation) storeFormatting(id int64, text string, wire []e2e.MessageEntityClass, outgoing bool) error {
	if len(wire) == 0 {
		return nil
	}
	if len(wire) > 256 {
		if outgoing {
			return refused("invalid formatting of the text")
		}
		return nil
	}
	encoded := utf16.Encode([]rune(text))
	boundary := func(at int) bool { return at == len(encoded) || encoded[at] < 0xdc00 || encoded[at] > 0xdfff }
	var entities []model.Entity
	for _, item := range wire {
		e := model.Entity{Offset: item.GetOffset(), Length: item.GetLength()}
		if e.Offset < 0 || e.Length <= 0 || e.Offset > len(encoded)-e.Length || !boundary(e.Offset) || !boundary(e.Offset+e.Length) {
			if outgoing {
				return refused("invalid formatting of the text")
			}
			continue
		}
		switch v := item.(type) {
		case *e2e.MessageEntityBold:
			e.Kind = model.EntityBold
		case *e2e.MessageEntityItalic:
			e.Kind = model.EntityItalic
		case *e2e.MessageEntityCode:
			e.Kind = model.EntityCode
		case *e2e.MessageEntityPre:
			e.Kind, e.Language = model.EntityPre, v.Language
		case *e2e.MessageEntityStrike:
			e.Kind = model.EntityStrike
		case *e2e.MessageEntityUnderline:
			e.Kind = model.EntityUnderline
		case *e2e.MessageEntityBlockquote:
			e.Kind = model.EntityQuote
		case *e2e.MessageEntitySpoiler:
			e.Kind = model.EntitySpoiler
		case *e2e.MessageEntityTextURL:
			e.Kind, e.URL = model.EntityURL, v.URL
		case *e2e.MessageEntityURL:
			e.Kind = model.EntityURL
		case *e2e.MessageEntityCustomEmoji:
			e.Kind, e.DocumentID = model.EntityEmoji, v.DocumentID
		default:
			continue
		}
		if len(e.URL) > 2048 || len(e.Language) > 128 {
			if outgoing {
				return refused("invalid formatting of the text")
			}
			continue
		}
		entities = append(entities, e)
	}
	if len(entities) == 0 {
		return nil
	}
	payload, err := json.Marshal(model.SortEntities(entities))
	if err != nil {
		return err
	}
	defer clear(payload)
	return m.exec("INSERT INTO secret_format(chat,random,entities) VALUES(?,?,?)", m.ID, id, payload)
}

func (m *mutation) formatMessage(msg *e2e.DecryptedMessage, entities []model.Entity) error {
	if len(entities) == 0 {
		return nil
	}
	if len(entities) > 256 {
		return refused("invalid formatting of the text")
	}
	var wire []e2e.MessageEntityClass
	for _, e := range model.SortEntities(entities) {
		o, n := e.Offset, e.Length
		switch e.Kind {
		case model.EntityEmoji:
			// An older peer is left the ordinary emoji the text has there.
			if m.PeerLayer >= formatLayer && e.DocumentID != 0 {
				wire = append(wire, &e2e.MessageEntityCustomEmoji{Offset: o, Length: n, DocumentID: e.DocumentID})
			}
		case model.EntityBold:
			wire = append(wire, &e2e.MessageEntityBold{Offset: o, Length: n})
		case model.EntityItalic:
			wire = append(wire, &e2e.MessageEntityItalic{Offset: o, Length: n})
		case model.EntityCode:
			wire = append(wire, &e2e.MessageEntityCode{Offset: o, Length: n})
		case model.EntityPre:
			wire = append(wire, &e2e.MessageEntityPre{Offset: o, Length: n, Language: e.Language})
		case model.EntityURL:
			wire = append(wire, &e2e.MessageEntityTextURL{Offset: o, Length: n, URL: e.URL})
		default:
			// Refuse to send a spoiler as plain text to an older peer.
			if m.PeerLayer < formatLayer {
				return ErrUnsupported
			}
			switch e.Kind {
			case model.EntityUnderline:
				wire = append(wire, &e2e.MessageEntityUnderline{Offset: o, Length: n})
			case model.EntityStrike:
				wire = append(wire, &e2e.MessageEntityStrike{Offset: o, Length: n})
			case model.EntityQuote:
				wire = append(wire, &e2e.MessageEntityBlockquote{Offset: o, Length: n})
			case model.EntitySpoiler:
				wire = append(wire, &e2e.MessageEntitySpoiler{Offset: o, Length: n})
			default:
				return refused("invalid formatting of the text")
			}
		}
	}
	if err := m.storeFormatting(msg.RandomID, msg.Message, wire, true); err != nil {
		return err
	}
	msg.SetEntities(wire)
	return nil
}
