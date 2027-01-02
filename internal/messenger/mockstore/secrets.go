// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"os"
	"slices"
	"sync"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/secretview"
	"komarugram/internal/messenger/sendfiles"
)

// Secrets is the demo with secret chats, which it pretends: nothing is encrypted,
// and the other side is a clock that accepts, receives, reads and answers. The
// client in a terminal has it for its demo; that of the client with windows has
// none.
type Secrets struct {
	*Store
	now func() time.Time

	secretMu sync.Mutex
	chats    []*demoSecret
	revision uint64
	last     int
	files    map[string][]byte
}

// demoSecret is a chat of Secrets.
type demoSecret struct {
	secretchat.Chat
	messages []secretchat.Message
	draft    *model.Draft
	slot     int
}

var (
	_ secretview.Store      = (*Secrets)(nil)
	_ secretview.MediaStore = (*Secrets)(nil)
)

// The secret chats the demo has as it starts, with Анна, Екатерина and Дмитрий.
const (
	DemoSecret = iota + 1
	DemoSecretInvitation
	DemoSecretClosed
)

// WithSecrets is store with secret chats, by the clock now.
func WithSecrets(store *Store, now func() time.Time) *Secrets {
	s := &Secrets{Store: store, now: now, last: 10, files: map[string][]byte{}, revision: 1}
	var key secretchat.Verification
	for i := range key {
		key[i] = byte(i*37 + 11)
	}
	add := func(id int, peer int64, state secretchat.State) *demoSecret {
		c := &demoSecret{Chat: secretchat.Chat{ID: id, Peer: peer, State: state, PeerLayer: 151, LastDate: now().Add(-time.Duration(id) * 7 * time.Minute).Unix()}}
		s.chats = append(s.chats, c)
		return c
	}
	open := add(DemoSecret, 2, secretchat.Established)
	open.Ready, open.Readable, open.Verification, open.TTL = true, true, key, 0
	past := func(minutes int) int { return int(now().Add(-time.Duration(minutes) * time.Minute).Unix()) }
	s.add(open, secretchat.Message{Outgoing: true, Date: past(40), Delivered: true, Read: true, Text: "Здесь нас никто не прочитает"})
	s.add(open, secretchat.Message{Date: past(38), Read: true, Text: "И правда, замок зелёный 🔒"})
	s.add(open, secretchat.Message{Date: past(9), TTL: 3600, Text: "Код от домофона 4815, через час исчезнет"})
	for i, kind := range []int{10, 0} {
		id := fmt.Sprintf("secret/demo/%d", i)
		data, err := demoPhotoJPEG(i+2, 800, 600)
		if err != nil {
			continue
		}
		s.files[id] = data
		s.add(open, secretchat.Message{Date: past(8 - i), TTL: kind, Attachment: &secretchat.Attachment{Kind: model.MessagePhoto,
			Media: &model.MessageMedia{ID: id, MIMEType: "image/jpeg", Width: 800, Height: 600, Size: int64(len(data))}}})
	}
	add(DemoSecretInvitation, 12, secretchat.Invited)
	closed := add(DemoSecretClosed, 9, secretchat.Closed)
	closed.Kept, closed.Readable = true, true
	s.add(closed, secretchat.Message{Date: past(300), Read: true, Text: "Закрываю, всё уже обсудили"})
	return s
}

// add puts m at the end of c; s.secretMu is held, or the store is new.
func (s *Secrets) add(c *demoSecret, m secretchat.Message) *secretchat.Message {
	c.slot++
	m.LocalID, m.RandomID = c.slot, int64(c.ID)<<32+int64(c.slot)
	if !m.Outgoing {
		m.LocalID = -c.slot
	}
	c.messages = append(c.messages, m)
	if m.Date > 0 {
		c.LastDate = int64(m.Date)
	}
	return &c.messages[len(c.messages)-1]
}

func (s *Secrets) told() {
	s.secretMu.Lock()
	s.revision++
	s.secretMu.Unlock()
	s.tellChanged()
}

// later does f to chat id in a while, with s.secretMu held.
func (s *Secrets) later(id int, in time.Duration, f func(*demoSecret)) {
	time.AfterFunc(in, func() {
		s.secretMu.Lock()
		if c := s.secret(id); c != nil {
			f(c)
		}
		s.secretMu.Unlock()
		s.told()
	})
}

func (s *Secrets) secret(id int) *demoSecret {
	for _, c := range s.chats {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (s *Secrets) SecretHasInbox() bool { return true }

func (s *Secrets) SecretStatus() (available, online bool, revision uint64) {
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	return true, true, s.revision
}

func (s *Secrets) SecretPeerName(id int64) string {
	for _, c := range s.Chats() {
		if c.ID == id {
			return c.Title
		}
	}
	return ""
}

func (s *Secrets) SecretAction(ctx context.Context, action secretchat.Action, dialog, user int64) ([]secretchat.Chat, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if action != secretchat.List {
		defer s.told()
	}
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	c := s.secret(model.SecretChatID(dialog))
	switch action {
	case secretchat.List:
		var out []secretchat.Chat
		for _, c := range s.chats {
			s.expire(c)
			c.Unread = 0
			for _, m := range c.messages {
				if !m.Outgoing && !m.Read {
					c.Unread++
				}
			}
			out = append(out, c.Chat)
		}
		return out, nil
	case secretchat.Start:
		s.last++
		c = &demoSecret{Chat: secretchat.Chat{ID: s.last, Peer: user, Initiator: true, State: secretchat.Waiting, LastDate: s.now().Unix()}}
		s.chats = append(s.chats, c)
		s.later(c.ID, 3*time.Second, s.establish)
		return []secretchat.Chat{c.Chat}, nil
	case secretchat.Retire:
		s.chats = nil
		return nil, nil
	}
	if c == nil {
		return nil, secretchat.ErrExchange
	}
	switch action {
	case secretchat.Accept:
		s.establish(c)
	case secretchat.Discard:
		s.chats = slices.DeleteFunc(s.chats, func(o *demoSecret) bool { return o == c })
	case secretchat.Pin, secretchat.Unpin:
		c.Pinned = action == secretchat.Pin
	}
	return []secretchat.Chat{c.Chat}, nil
}

func (s *Secrets) establish(c *demoSecret) {
	c.State, c.PeerLayer, c.Ready, c.Readable = secretchat.Established, 151, true, true
	for i := range c.Verification {
		c.Verification[i] = byte(c.ID*53 + i*29)
	}
}

// expire drops what had its time.
func (s *Secrets) expire(c *demoSecret) {
	now := s.now().Unix()
	c.messages = slices.DeleteFunc(c.messages, func(m secretchat.Message) bool { return m.Expires > 0 && m.Expires <= now })
}

// sent has the other side take message random of c, read it, and answer a text.
func (s *Secrets) sent(c *demoSecret, random int64, answers bool) {
	change := func(c *demoSecret, f func(*secretchat.Message)) {
		for i := range c.messages {
			if c.messages[i].RandomID == random {
				f(&c.messages[i])
			}
		}
	}
	s.later(c.ID, time.Second, func(c *demoSecret) {
		change(c, func(m *secretchat.Message) { m.Date, m.Delivered = int(s.now().Unix()), true })
	})
	s.later(c.ID, 3*time.Second, func(c *demoSecret) {
		change(c, func(m *secretchat.Message) {
			if m.Read = true; m.TTL > 0 {
				m.Expires = s.now().Unix() + int64(m.TTL)
			}
		})
		if answers {
			s.add(c, secretchat.Message{Date: int(s.now().Unix()), TTL: c.TTL, Text: "Вижу 👀"})
		}
	})
}

func (s *Secrets) SecretMessages(ctx context.Context, dialog int64, op secretchat.Operation) ([]secretchat.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if op.Kind != secretchat.History {
		defer s.told()
	}
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	c := s.secret(model.SecretChatID(dialog))
	if c == nil {
		return nil, secretchat.ErrExchange
	}
	s.expire(c)
	now := s.now().Unix()
	switch op.Kind {
	case secretchat.SendText:
		if !c.Ready {
			return nil, secretchat.ErrNotReady
		}
		m := *s.add(c, secretchat.Message{Outgoing: true, TTL: c.TTL, Text: op.Text, Entities: op.Entities, ReplyTo: op.ReplyTo})
		c.draft = nil
		s.sent(c, m.RandomID, true)
		return []secretchat.Message{m}, nil
	case secretchat.MarkRead:
		for i := range c.messages {
			if m := &c.messages[i]; !m.Outgoing && !m.Read && m.Date <= op.MaxDate {
				if m.Read = true; m.TTL > 0 && !m.TimedMedia() {
					m.Expires = now + int64(m.TTL)
				}
			}
		}
	case secretchat.OpenContent:
		for i := range c.messages {
			if m := &c.messages[i]; m.RandomID == op.RandomID {
				m.Opened, m.Expires = true, now+int64(m.TTL)
			}
		}
	case secretchat.SetTTL:
		c.TTL = op.TTL
		s.add(c, secretchat.Message{Outgoing: true, Date: int(now), Delivered: true, Timer: &op.TTL})
	case secretchat.Delete:
		c.messages = slices.DeleteFunc(c.messages, func(m secretchat.Message) bool { return slices.Contains(op.RandomIDs, m.RandomID) })
	case secretchat.ClearHistory:
		c.messages = nil
	}
	return slices.Clone(c.messages), nil
}

func (s *Secrets) SecretFiles(ctx context.Context, dialog int64, out model.OutgoingMessage) ([]secretchat.Message, error) {
	defer s.told()
	var attached []secretchat.Attachment
	if out.Item != nil {
		attached = append(attached, secretchat.Attachment{Kind: out.Item.Media.Kind, Media: out.Item.Media.Media})
	}
	if out.Files != nil {
		for i, path := range out.Files.Paths {
			f, err := sendfiles.Inspect(path)
			if err != nil {
				return nil, err
			}
			media := &model.MessageMedia{ID: fmt.Sprintf("secret/demo/sent/%d/%d", out.RandomID, i), FileName: f.Name, MIMEType: f.MIME, Size: f.Size}
			a := secretchat.Attachment{Kind: model.MessageFile, Media: media}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			if f.Kind == sendfiles.KindPhoto && !out.Files.Documents {
				if size, err := jpeg.DecodeConfig(bytes.NewReader(data)); err == nil {
					media.Width, media.Height = size.Width, size.Height
				}
				a.Kind = model.MessagePhoto
			}
			if len(out.Files.Paths) > 1 {
				a.Group = out.RandomID
			}
			s.secretMu.Lock()
			s.files[media.ID] = data
			s.secretMu.Unlock()
			attached = append(attached, a)
		}
	}
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	c := s.secret(model.SecretChatID(dialog))
	if c == nil || !c.Ready || len(attached) == 0 {
		return nil, secretchat.ErrOperation
	}
	var messages []secretchat.Message
	for i := range attached {
		m := secretchat.Message{Outgoing: true, TTL: c.TTL, Attachment: &attached[i]}
		if i == 0 {
			m.Text, m.Entities = out.Text, out.Entities
		}
		m = *s.add(c, m)
		s.sent(c, m.RandomID, false)
		messages = append(messages, m)
	}
	return messages, nil
}

func (s *Secrets) SecretMedia(ctx context.Context, m model.Message) ([]byte, error) {
	s.secretMu.Lock()
	data, ok := s.files[m.Media.ID]
	s.secretMu.Unlock()
	if ok {
		return slices.Clone(data), nil
	}
	return s.Store.Media(ctx, m)
}

func (s *Secrets) SecretPicker(ctx context.Context, tab model.PickerTab) (model.PickerPage, error) {
	return s.Picker(ctx, model.PickerRequest{Tab: tab})
}

func (s *Secrets) SecretDraft(ctx context.Context, dialog int64) (*model.Draft, error) {
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	if c := s.secret(model.SecretChatID(dialog)); c != nil {
		return c.draft, ctx.Err()
	}
	return nil, secretchat.ErrOperation
}

func (s *Secrets) SaveSecretDraft(ctx context.Context, dialog int64, d *model.Draft) error {
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	if c := s.secret(model.SecretChatID(dialog)); c != nil {
		c.draft = d
		return ctx.Err()
	}
	return secretchat.ErrOperation
}
