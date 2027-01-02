// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// Only track peers whose settings have been opened. A delete update has
// no template flag and might concern an unrelated private conversation.
func (s *Store) WelcomeRevision(chat int64) uint64 {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.welcomeRev == nil {
		c.welcomeRev = make(map[int64]uint64)
	}
	if c.welcomeRev[chat] == 0 {
		c.welcomeRev[chat] = 1
	}
	return c.welcomeRev[chat]
}

func (s *Store) invalidateWelcome(chat int64) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.welcomeRev[chat] != 0 {
		c.welcomeRev[chat]++
	}
}

func (p peerRecord) canWelcome() bool {
	m, ok := p.management()
	return ok && m.Can(model.AdminWelcome)
}

func (s *Store) WelcomeMessages(ctx context.Context, chat int64) (model.WelcomeList, error) {
	var list model.WelcomeList
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return list, err
	}
	defer done()
	if !p.canWelcome() {
		return list, model.ErrChatInaccessible
	}
	result, err := api.EphemeralGetWelcomeMessages(ctx, &tg.EphemeralGetWelcomeMessagesRequest{Peer: p.input()})
	if err != nil {
		return list, err
	}
	list.Limit = s.manageLimits().WelcomeMax
	// With the initial zero hash, the matching snapshot is the empty list.
	if _, ok := result.(*tg.EphemeralWelcomeMessagesNotModified); ok {
		return list, nil
	}
	data, ok := result.(*tg.EphemeralWelcomeMessages)
	if !ok {
		return list, model.ErrChatInaccessible
	}
	c := s.history
	c.mu.Lock()
	names, _ := c.peerNames()
	account := c.account
	c.mu.Unlock()
	seen := map[int]bool{}
	for _, d := range data.Messages {
		if d.ID <= 0 || seen[d.ID] || d.PeerID != nil && peerID(d.PeerID) != chat {
			continue
		}
		seen[d.ID] = true
		raw := &tg.Message{FromID: d.FromID, PeerID: outgoingPeer(p), Out: d.Out, Date: d.Date, Message: d.Message, Entities: d.Entities,
			Transcribed: d.Transcribed, TranscriptionTimestamps: d.TranscriptionTimestamps,
			Media: d.Media, Noforwards: d.Noforwards, InvertMedia: d.InvertMedia}
		if rich, ok := d.GetRichMessage(); ok {
			raw.SetRichMessage(rich)
		}
		m, ref := convertMessage(account, raw, names)
		refs, _ := messageRefs(raw, m, ref)
		if len(refs) > 0 {
			c.mu.Lock()
			if c.refs == nil {
				c.refs = make(map[string]fileLocation)
			}
			for k, v := range refs {
				c.refs[k] = v
			}
			c.mu.Unlock()
		}
		m.WelcomeID = d.ID
		list.Messages = append(list.Messages, m)
	}
	slices.SortFunc(list.Messages, func(a, b model.Message) int {
		if n := a.Date.Compare(b.Date); n != 0 {
			return n
		}
		return a.WelcomeID - b.WelcomeID
	})
	return list, nil
}

func (s *Store) SendWelcome(ctx context.Context, chat int64, msg model.OutgoingMessage) error {
	if err := msg.Validate(); err != nil {
		return err
	}
	if msg.ReplyTo != 0 || !msg.Schedule.IsZero() || msg.InlineChoice() != nil || msg.Story != nil || len(msg.Tasks) > 0 ||
		msg.Files != nil && (len(msg.Files.Paths) != 1 || msg.Files.TTL(0) != 0) {
		return model.ErrEphemeralUnsupported
	}
	ctx, api, p, _, done, err := s.peerWork(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	if !p.canWelcome() {
		return model.ErrChatInaccessible
	}
	media, err := s.ephemeralMedia(ctx, api, chat, msg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	updates, err := api.EphemeralSendMessage(ctx, &tg.EphemeralSendMessageRequest{
		Welcome: true, Peer: p.input(), ReceiverID: &tg.InputUserEmpty{}, RandomID: msg.RandomID,
		Message: msg.Text, Entities: inputEntities(msg.Entities), Media: media,
	})
	if err != nil {
		return err
	}
	s.invalidateWelcome(chat)
	return s.Handle(ctx, updates)
}

func (s *Store) EditWelcome(ctx context.Context, chat int64, id int, text string, entities []model.Entity) error {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	if !p.canWelcome() || id <= 0 {
		return model.ErrEditForbidden
	}
	req := &tg.EphemeralEditMessageRequest{Welcome: true, Peer: p.input(), ReceiverID: &tg.InputUserEmpty{}, ID: id, Entities: inputEntities(entities)}
	req.SetMessage(text) // Empty captions still carry the message flag.
	updates, err := api.EphemeralEditMessage(ctx, req)
	if tgerr.Is(err, "MESSAGE_NOT_MODIFIED") {
		return model.ErrMessageNotModified
	}
	if err != nil {
		return err
	}
	s.invalidateWelcome(chat)
	return s.Handle(ctx, updates)
}

func (s *Store) DeleteWelcome(ctx context.Context, chat int64, ids []int, all bool) error {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	if !p.canWelcome() || all != (len(ids) == 0) || slices.ContainsFunc(ids, func(id int) bool { return id <= 0 }) {
		return model.ErrChatInaccessible
	}
	// Refresh even if only part of a multi-selection was deleted.
	defer func() { s.invalidateWelcome(chat); s.changed() }()
	if all {
		ok, err := api.EphemeralDeleteAllWelcomeMessages(ctx, p.input())
		if err != nil {
			return err
		}
		if !ok {
			return model.ErrEphemeralGone
		}
		return nil
	}
	for _, id := range ids {
		ok, err := api.EphemeralDeleteWelcomeMessage(ctx, &tg.EphemeralDeleteWelcomeMessageRequest{Peer: p.input(), ID: id})
		if err != nil {
			return err
		}
		if !ok {
			return model.ErrEphemeralGone
		}
	}
	return nil
}
