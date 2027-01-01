// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

type outgoingForward struct {
	Source  peerRecord
	IDs     []model.MessageID
	Options model.ForwardOptions
}

func (s *Store) queueForward(ctx context.Context, from int64, ids []model.MessageID, to int64, wait bool, options model.ForwardOptions) error {
	if model.IsSecretDialog(from) || model.IsSecretDialog(to) {
		return errUnknownPeer
	}
	options.DropCaptions = options.DropCaptions && options.DropAuthor
	options.DropAlbumCaptions = maps.Clone(options.DropAlbumCaptions)
	if len(ids) == 0 {
		return nil
	}
	if err := options.Schedule.Validate(len(ids)); err != nil {
		return err
	}
	if !s.CanSend(to) {
		return errors.New("cannot forward to this chat")
	}
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	id := int64(binary.LittleEndian.Uint64(random[:]))
	if id == 0 {
		id = 1
	}
	shownFrom := from
	from = s.realChat(from)
	c := s.history
	c.mu.Lock()
	source, knownSource := c.peers[from]
	var ephemeralID int
	if len(ids) == 1 && ids[0] < 0 {
		e := c.ephemeralRow(from, ids[0])
		if e == nil || e.anchor != 0 || e.message.NoForwards || source.Rights.NoForwards {
			c.mu.Unlock()
			return model.ErrEphemeralGone
		}
		ephemeralID = e.id
	}
	real, top := c.threadChat(to)
	target, knownTarget := c.peers[real]
	if c.isTopic(to) && top == model.GeneralTopic {
		top = 0
	}
	var threadCopy *thread
	if thread := c.threads[to]; thread != nil {
		copy := *thread
		threadCopy = &copy
	}
	shown := map[model.MessageID]model.Message{}
	if h := c.histories[shownFrom]; h != nil {
		for _, m := range h.Messages {
			shown[m.Key.MessageID] = m
		}
	}
	cache := c.cache
	c.mu.Unlock()
	if ephemeralID != 0 {
		if !options.Schedule.IsZero() {
			return model.ErrEphemeralUnsupported
		}
		ctx, api, p, _, done, err := s.peerOperation(ctx, real)
		if err != nil {
			return err
		}
		defer done()
		author, caption := options.Drops(ids[0])
		updates, err := api.MessagesForwardMessages(ctx, &tg.MessagesForwardMessagesRequest{
			FromPeer: source.input(), ToPeer: p.input(), FromEphemeral: true, ID: []int{ephemeralID}, RandomID: []int64{id},
			Silent: options.Silent, DropAuthor: author, DropMediaCaptions: caption, TopMsgID: top,
		})
		if err != nil {
			return err
		}
		return s.Handle(ctx, updates)
	}
	if !knownSource || !knownTarget || cache == nil {
		return errors.New("unknown forwarding peer")
	}
	if err := s.checkSchedule(target, options.Schedule); err != nil {
		return err
	}
	e := &outgoingEntry{Chat: to, Peer: target, Top: top, Request: model.OutgoingMessage{RandomID: id, Paced: options.Paced, Schedule: options.Schedule, Silent: options.Silent}, Created: time.Now(), Done: map[int64]int{}, Forward: &outgoingForward{Source: source, IDs: slices.Clone(ids)}, result: &outgoingResult{done: make(chan struct{})}}
	if threadCopy != nil {
		e.ThreadPost, e.Topic, e.ThreadTop = threadCopy.post, threadCopy.topic, threadCopy.top
	}
	e.Forward.Options = options
	e.LocalEmoji = s.local().Media && !s.Premium().Active && !s.savedChat(to)
	for _, messageID := range ids {
		if messageID <= 0 {
			return errors.New("cannot forward a local message")
		}
		m, found := shown[messageID]
		if !found {
			m, found, _ = cache.Message(ctx, from, int(messageID))
		}
		if !found {
			_, _ = cache.Get(ctx, fmt.Sprintf("lookup/%d/%d", from, messageID), &m)
		}
		if m.NoForwards {
			return errors.New("message forwarding is protected")
		}
		f := m.Forwarded(model.ForwardSource{Chat: from, Name: source.Name, Saved: source.Rights.Self || s.savedChat(from)}, options)
		pending, err := s.outgoingMessages(ctx, to, model.OutgoingMessage{Schedule: options.Schedule, Text: f.Text, Entities: f.Entities}, e.Created)
		if err != nil {
			return err
		}
		p := pending[0]
		p.msg.Kind, p.msg.Media, p.msg.Todo, p.msg.Poll = f.Kind, f.Media, f.Todo, f.Poll
		p.msg.ForwardFromID, p.msg.ForwardName, p.msg.ForwardPostID = f.ForwardFromID, f.ForwardName, f.ForwardPostID
		p.msg.ForwardDate = f.ForwardDate
		if m.GroupedID != 0 {
			p.msg.GroupedID = id ^ m.GroupedID
			if p.msg.GroupedID == 0 {
				p.msg.GroupedID = 1
			}
		}
		p.msg.ContentRevision = model.Revision(p.msg)
		e.Messages = append(e.Messages, p.msg)
		e.pending = append(e.pending, p)
	}
	q := &s.outbox
	if err := func() error {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.closed {
			return errors.New("outbox: closed")
		}
		if err := cache.PutOutgoing(ctx, id, e, nil); err != nil {
			return err
		}
		c.mu.Lock()
		c.pending.list = append(c.pending.list, e.pending...)
		c.touchPending(to)
		c.mu.Unlock()
		s.addPaced(e)
		q.entries = append(q.entries, e)
		s.notePaced()
		if !options.Schedule.IsZero() {
			s.scheduled.revision.Add(1)
		}
		return nil
	}(); err != nil {
		return err
	}
	s.changed()
	s.startOutgoing()
	if wait {
		return s.waitOutgoingResult(ctx, e)
	}
	return nil
}

func (s *Store) deliverForward(ctx context.Context, e *outgoingEntry) error {
	s.history.mu.Lock()
	api := s.history.api
	s.history.mu.Unlock()
	if api == nil {
		return errNotConnected
	}
	if !s.CanSend(e.Chat) {
		return errors.New("cannot forward to this chat")
	}
	ids, asked := e.Forward.IDs, false
	for start := 0; start < len(ids); {
		dropAuthor, dropCaptions := e.Forward.Options.Drops(ids[start])
		// Caption flags apply to the whole RPC. Split at flag changes
		// without changing message order or retry identities.
		end := start + 1
		for end < min(start+100, len(ids)) {
			author, captions := e.Forward.Options.Drops(ids[end])
			if author != dropAuthor || captions != dropCaptions {
				break
			}
			end++
		}
		req := &tg.MessagesForwardMessagesRequest{FromPeer: e.Forward.Source.input(), ToPeer: e.Peer.input(), TopMsgID: e.Top}
		req.DropAuthor, req.DropMediaCaptions = dropAuthor, dropCaptions
		for i := start; i < end; i++ {
			identity := outgoingRandomID(e.Request.RandomID, i)
			if _, done := s.part(e, identity); done {
				continue
			}
			req.ID = append(req.ID, int(ids[i]))
			req.RandomID = append(req.RandomID, identity)
		}
		start = end
		if len(req.ID) == 0 {
			continue
		}
		if asked && e.Request.Paced {
			select {
			case <-time.After(outgoingPace):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		asked = true
		date, err := s.scheduleRequest(e, req, sendLaterAfter)
		if err != nil {
			return err
		}
		res, err := api.MessagesForwardMessages(ctx, req)
		if err != nil {
			return fmt.Errorf("forward: %w", err)
		}
		if err := s.acceptOutgoing(ctx, e, res, req.RandomID, date); err != nil {
			return err
		}
		_ = s.Handle(ctx, res)
	}
	return s.restoreOutgoingEmoji(ctx, e)
}
