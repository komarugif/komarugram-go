// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// Neither Telegram's ephemeral ids nor these local rows belong to history
// pages. Keep them out of the database, global delete list and dialog previews.
// The conversation mutex protects this state.
type ephemeralState struct {
	byChat   map[int64][]*ephemeralEntry
	seq      int
	commands map[int64][]privateCommand
	// A callback answer may arrive without a topic or reply header.
	callbackTopic map[callbackOrigin]int
	timer         *time.Timer
}

type callbackOrigin struct{ chat, bot int64 }

type ephemeralEntry struct {
	id, reply, top, anchor int
	receiver               int64
	message                model.Message
}

func (c *conversation) ephemeralRow(chat int64, row model.MessageID) *ephemeralEntry {
	for _, e := range c.ephemeral.byChat[chat] {
		if e.message.Key.MessageID == row {
			return e
		}
	}
	return nil
}

func (s *Store) applyEphemeral(d tg.EphemeralMessage, edit bool) {
	if d.WelcomeTemplate {
		if d.PeerID != nil {
			s.invalidateWelcome(peerID(d.PeerID))
		}
		return
	}
	if d.ID == 0 || d.FromID == nil {
		return
	}
	self := s.Me().ID
	if self != 0 && (!d.Out && d.ReceiverID != self || d.Out && peerID(d.FromID) != self) {
		return
	}
	peer := d.PeerID
	if _, direct := peer.(*tg.PeerUser); direct || peer == nil {
		peer = d.FromID
		if d.Out {
			peer = &tg.PeerUser{UserID: d.ReceiverID}
		}
	}
	chat := peerID(peer)
	if chat == 0 {
		return
	}
	raw := &tg.Message{FromID: d.FromID, PeerID: peer, Out: d.Out, Date: d.Date, Message: d.Message, Entities: d.Entities,
		Transcribed: d.Transcribed, TranscriptionTimestamps: d.TranscriptionTimestamps,
		Media: d.Media, ReplyMarkup: d.ReplyMarkup, ReplyTo: d.ReplyTo, Noforwards: d.Noforwards, InvertMedia: d.InvertMedia}
	if rich, ok := d.GetRichMessage(); ok {
		raw.SetRichMessage(rich)
	}
	c := s.history
	c.mu.Lock()
	names, _ := c.peerNames()
	account := c.account
	c.mu.Unlock()
	m, ref := convertMessage(account, raw, names)
	refs, _ := messageRefs(raw, m, ref)
	// A keyboard in a private message must not replace the chat keyboard.
	m.Keyboard, m.KeyboardHide = nil, false
	next := ephemeralEntry{id: d.ID, top: d.TopMsgID, receiver: d.ReceiverID, anchor: d.AnchorMsgID}
	if r, ok := d.ReplyTo.(*tg.MessageReplyHeader); ok {
		if r.ReplyToEphemeral {
			next.reply = r.ReplyToMsgID
			m.ReplyToMessageID = 0
		}
		if next.top == 0 {
			next.top = r.ReplyToTopID
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return
	}
	state := &c.ephemeral
	if state.byChat == nil {
		state.byChat = make(map[int64][]*ephemeralEntry)
	}
	var found *ephemeralEntry
	for _, e := range state.byChat[chat] {
		if e.id == d.ID {
			found = e
			break
		}
	}
	if found != nil {
		if !edit {
			return
		}
		m.Key = found.message.Key
		if next.anchor == 0 {
			next.anchor = found.anchor
		}
		if next.top == 0 {
			next.top = found.top
		}
		if d.ReplyTo == nil {
			next.reply = found.reply
			m.ReplyToMessageID = found.message.ReplyToMessageID
		}
	} else {
		if !d.Out && next.top == 0 && d.ReplyTo == nil {
			origin := callbackOrigin{chat, m.SenderID}
			next.top = state.callbackTopic[origin]
			delete(state.callbackTopic, origin)
		}
		if next.anchor != 0 {
			// At most one private version per original message.
			c.dropEphemeral(chat, func(e *ephemeralEntry) bool { return e.anchor == next.anchor })
		}
		state.seq++
		// Streamed drafts start at -1, pending outbox rows at -(1<<30).
		m.Key.MessageID = -model.MessageID(1<<29 + state.seq)
		found = new(ephemeralEntry)
		state.byChat[chat] = append(state.byChat[chat], found)
	}
	m.Ephemeral = &model.Ephemeral{Receiver: names[d.ReceiverID], CanReply: !d.Out && c.peers[m.SenderID].Rights.Bot, Anchored: next.anchor != 0}
	if d.Out && m.Ephemeral.Receiver == "" {
		m.Ephemeral.Receiver = c.peers[d.ReceiverID].Username
	}
	if len(refs) > 0 && c.refs == nil {
		c.refs = make(map[string]fileLocation)
	}
	for k, v := range refs {
		c.refs[k] = v
	}
	next.message = m
	*found = next
	// A reply may arrive before its target. Resolve it in the display copy.
	c.touchEphemeral(chat)
	if state.timer == nil {
		state.timer = time.AfterFunc(time.Hour, s.pruneEphemeral)
	}
}

func (c *conversation) touchEphemeral(chat int64) {
	c.touchPending(chat)
	for id, t := range c.threads {
		if t.group == chat {
			c.touchPending(id)
		}
	}
}

func (c *conversation) dropEphemeral(chat int64, match func(*ephemeralEntry) bool) bool {
	old := c.ephemeral.byChat[chat]
	keep := slices.DeleteFunc(old, match)
	if len(keep) == len(old) {
		return false
	}
	if len(keep) == 0 {
		delete(c.ephemeral.byChat, chat)
	} else {
		c.ephemeral.byChat[chat] = keep
	}
	c.touchEphemeral(chat)
	return true
}

func (s *Store) removeEphemeral(chat int64, ids []int) {
	c := s.history
	c.mu.Lock()
	c.dropEphemeral(chat, func(e *ephemeralEntry) bool { return slices.Contains(ids, e.id) })
	c.mu.Unlock()
}

func (s *Store) pruneEphemeral() {
	c := s.history
	c.mu.Lock()
	cutoff := time.Now().Add(-48 * time.Hour)
	changed := false
	for chat := range c.ephemeral.byChat {
		if c.dropEphemeral(chat, func(e *ephemeralEntry) bool { return !e.message.Date.After(cutoff) }) {
			changed = true
		}
	}
	c.ephemeral.timer = nil
	if !c.closing && len(c.ephemeral.byChat) > 0 {
		c.ephemeral.timer = time.AfterFunc(time.Hour, s.pruneEphemeral)
	}
	c.mu.Unlock()
	if changed {
		s.changed()
	}
}

// showEphemeral works only on the already copied display slice. An
// anchored button update replaces the visible content until reverted.
func (c *conversation) showEphemeral(chat int64, out []model.Message, loaded func(model.Message) bool) []model.Message {
	real, root := c.threadChat(chat)
	entries := c.ephemeral.byChat[real]
	if t := c.threads[chat]; len(entries) == 0 || t != nil && t.pins != 0 {
		return out
	}
	byID := make(map[int]*ephemeralEntry, len(entries))
	for _, e := range entries {
		byID[e.id] = e
	}
	for _, e := range entries {
		m := e.message
		m.Key.ChatID = chat
		top := e.top
		if parent := byID[e.reply]; parent != nil {
			m.ReplyToMessageID = parent.message.Key.MessageID
			// Walk nested replies even when updates arrived in reverse order.
			// Bound the walk in case a malformed chain contains a cycle.
			for left := len(entries); top == 0 && parent != nil && left > 0; left-- {
				top = parent.top
				parent = byID[parent.reply]
			}
		}
		if e.anchor != 0 {
			replaced := false
			for i, base := range out {
				if int(base.Key.MessageID) != e.anchor || base.Deleted || base.GroupedID != 0 || base.Kind == model.MessageService {
					continue
				}
				m.Date, m.SenderName, m.SenderID = base.Date, base.SenderName, base.SenderID
				m.NoForwards = m.NoForwards || base.NoForwards
				m.ContentRevision = model.Revision(m)
				out[i] = m
				replaced = true
				break
			}
			if replaced {
				continue
			}
			// Telegram Desktop shows a standalone private message if the
			// original cannot be replaced (for instance an album).
			info := *m.Ephemeral
			info.Anchored = false
			m.Ephemeral = &info
		}
		if isThread(chat) && top != root && !(c.isTopic(chat) && root == model.GeneralTopic && top == 0) {
			continue
		}
		if !loaded(m) {
			continue
		}
		m.ReplyToTopID = model.MessageID(top)
		m.ContentRevision = model.Revision(m)
		out = append(out, m)
	}
	return out
}

func (s *Store) ReportEphemeral(ctx context.Context, key model.MessageKey, option []byte, comment string) (model.EphemeralReport, error) {
	var result model.EphemeralReport
	chat := s.realChat(key.ChatID)
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return result, err
	}
	defer done()
	c := s.history
	c.mu.Lock()
	e := c.ephemeralRow(chat, key.MessageID)
	if e == nil || e.message.Outgoing {
		c.mu.Unlock()
		return result, model.ErrEphemeralGone
	}
	id := e.id
	c.mu.Unlock()
	res, err := api.EphemeralReportMessage(ctx, &tg.EphemeralReportMessageRequest{Peer: p.input(), ID: id, Option: option, Message: comment})
	if err != nil {
		return result, err
	}
	switch r := res.(type) {
	case *tg.ReportResultChooseOption:
		result.Title = r.Title
		for _, o := range r.Options {
			result.Options = append(result.Options, model.EphemeralOption{Text: o.Text, Code: o.Option})
		}
	case *tg.ReportResultAddComment:
		result.Comment, result.Optional = r.Option, r.Optional
	case *tg.ReportResultReported:
		result.Reported = true
	default:
		return result, model.ErrEphemeralGone
	}
	return result, nil
}

func (s *Store) deleteEphemeral(ctx context.Context, chat int64, row model.MessageID) error {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	c := s.history
	c.mu.Lock()
	e := c.ephemeralRow(chat, row)
	if e == nil {
		c.mu.Unlock()
		return model.ErrEphemeralGone
	}
	receiver, id := c.peers[e.receiver], e.id
	user := e.receiver
	c.mu.Unlock()
	var to tg.InputUserClass = receiver.inputUser()
	if user == s.Me().ID {
		to = &tg.InputUserSelf{}
	} else if receiver.ID == 0 {
		return model.ErrEphemeralGone
	}
	ok, err := api.EphemeralDeleteMessage(ctx, &tg.EphemeralDeleteMessageRequest{Peer: p.input(), ReceiverID: to, ID: id})
	if err != nil {
		return err
	}
	if !ok {
		return model.ErrEphemeralGone
	}
	s.removeEphemeral(chat, []int{id})
	s.changed()
	return nil
}
