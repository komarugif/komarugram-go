// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tg/e2e"
)

// Telegram for Android puts the constructors of its cloud layer into
// private messages as they are, above the layer both sides agreed on: the
// entity of a quote, of a TON address, of a mention, the sticker mark of a
// document. One of them must not cost the conversation. What is known is
// read, what is not leaves the text it came with, and the slot is taken in
// either case.
const (
	entityBlockquote       = 0xf1ccaaac
	entityTONAddress       = 0xfdabbfcd
	entityMentionName      = 0xdc7b1140
	entityInputMentionName = 0x208e68c9
	entityFormattedDate    = 0x904ac7c7
	attributeHasStickers   = 0x9801d2f7
)

// unknownMedia stands for content this version cannot read: it has no
// sticker, so incomingAttachment refuses it and a placeholder is shown.
func unknownMedia() e2e.DecryptedMessageMediaClass {
	return &e2e.DecryptedMessageMediaExternalDocument{}
}

// lenientLayer reads an authenticated layer the generated codec refused.
func lenientLayer(data []byte, id int64) (*e2e.DecryptedMessageLayer, error) {
	b := bin.Buffer{Buf: data}
	var l e2e.DecryptedMessageLayer
	err := b.ConsumeID(e2e.DecryptedMessageLayerTypeID)
	if err != nil {
		return nil, ErrUnsupported
	}
	if l.RandomBytes, err = b.Bytes(); err != nil {
		return nil, ErrExchange
	}
	for _, v := range []*int{&l.Layer, &l.InSeqNo, &l.OutSeqNo} {
		if *v, err = b.Int(); err != nil {
			return nil, ErrExchange
		}
	}
	l.Message, err = openRaw(b.Buf, id)
	return &l, err
}

func openRaw(data []byte, id int64) (e2e.DecryptedMessageClass, error) {
	b := bin.Buffer{Buf: data}
	kind, err := b.ID()
	if err != nil {
		return nil, ErrExchange
	}
	switch kind {
	case e2e.DecryptedMessageServiceTypeID:
		random, err := b.Long()
		if err != nil || random != id {
			return nil, ErrExchange
		}
		// Android passes over an action it does not know as well.
		return &e2e.DecryptedMessageService{RandomID: id, Action: &e2e.DecryptedMessageActionNoop{}}, nil
	case e2e.DecryptedMessageTypeID, e2e.DecryptedMessage46TypeID:
		return lenientMessage(&b, id)
	}
	return &e2e.DecryptedMessage{RandomID: id, Media: unknownMedia()}, nil
}

// lenientMessage keeps all that comes before the first thing it cannot
// read: nothing after that has a known place.
func lenientMessage(b *bin.Buffer, id int64) (e2e.DecryptedMessageClass, error) {
	m := &e2e.DecryptedMessage{}
	if m.Flags.Decode(b) != nil {
		return nil, ErrExchange
	}
	m.Silent = m.Flags.Has(5)
	var err error
	if m.RandomID, err = b.Long(); err != nil || m.RandomID != id {
		return nil, ErrExchange
	}
	if m.TTL, err = b.Int(); err != nil {
		return nil, ErrExchange
	}
	if m.Message, err = b.String(); err != nil {
		return nil, ErrExchange
	}
	if m.Flags.Has(9) {
		if m.Media, err = lenientMedia(b); err != nil {
			m.Media = unknownMedia()
			return m, nil
		}
	}
	if m.Flags.Has(7) {
		n, err := b.VectorHeader()
		if err != nil {
			return m, nil
		}
		for range n {
			e, err := lenientEntity(b)
			if err != nil {
				return m, nil
			}
			if e != nil {
				m.Entities = append(m.Entities, e)
			}
		}
	}
	if m.Flags.Has(11) {
		if m.ViaBotName, err = b.String(); err != nil {
			return m, nil
		}
	}
	if m.Flags.Has(3) {
		if m.ReplyToRandomID, err = b.Long(); err != nil {
			return m, nil
		}
	}
	if m.Flags.Has(17) {
		m.GroupedID, _ = b.Long()
	}
	return m, nil
}

// lenientEntity returns nil for one that is passed over.
func lenientEntity(b *bin.Buffer) (e2e.MessageEntityClass, error) {
	kind, err := b.PeekID()
	if err != nil {
		return nil, err
	}
	skip := 0
	switch kind {
	case entityBlockquote:
		_, _ = b.ID()
		if _, err := b.Int(); err != nil { // collapsed
			return nil, err
		}
		q := &e2e.MessageEntityBlockquote{}
		if q.Offset, err = b.Int(); err != nil {
			return nil, err
		}
		q.Length, err = b.Int()
		return q, err
	case entityInputMentionName:
		_, _ = b.ID()
		for range 2 {
			if _, err := b.Int(); err != nil {
				return nil, err
			}
		}
		_, err := tg.DecodeInputUser(b)
		return nil, err
	case entityTONAddress:
		skip = 2
	case entityMentionName, entityFormattedDate:
		skip = 4
	default:
		return e2e.DecodeMessageEntity(b)
	}
	_, _ = b.ID()
	for range skip {
		if _, err := b.Int(); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func lenientMedia(b *bin.Buffer) (e2e.DecryptedMessageMediaClass, error) {
	kind, err := b.PeekID()
	if err != nil {
		return nil, err
	}
	if kind != e2e.DecryptedMessageMediaDocumentTypeID {
		return e2e.DecodeDecryptedMessageMedia(b)
	}
	_, _ = b.ID()
	d := &e2e.DecryptedMessageMediaDocument{}
	if d.Thumb, err = b.Bytes(); err != nil {
		return nil, err
	}
	if d.ThumbW, err = b.Int(); err != nil {
		return nil, err
	}
	if d.ThumbH, err = b.Int(); err != nil {
		return nil, err
	}
	if d.MimeType, err = b.String(); err != nil {
		return nil, err
	}
	if d.Size, err = b.Long(); err != nil {
		return nil, err
	}
	if d.Key, err = b.Bytes(); err != nil {
		return nil, err
	}
	if d.Iv, err = b.Bytes(); err != nil {
		return nil, err
	}
	n, err := b.VectorHeader()
	if err != nil {
		return nil, err
	}
	for range n {
		if kind, err := b.PeekID(); err == nil && kind == attributeHasStickers {
			_, _ = b.ID()
			continue
		}
		a, err := e2e.DecodeDocumentAttribute(b)
		if err != nil {
			return nil, err
		}
		d.Attributes = append(d.Attributes, a)
	}
	d.Caption, err = b.String()
	return d, err
}
