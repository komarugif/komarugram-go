// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// Check again just before the RPC: an upload, a retry or a spell offline
// can outlast the chosen date. Never silently send an expired request.
func (s *Store) checkSchedule(peer peerRecord, when model.Schedule) error {
	if when.IsZero() {
		return nil
	}
	if when.WhenOnline {
		if peer.Kind != "user" || peer.Rights.Bot || peer.Rights.Self || peer.ID == s.Me().ID || peer.ID == 777000 {
			return errors.New("send when online needs a private chat with another user")
		}
	} else if when.At.Unix() < s.serverNow().Add(model.MinScheduleDelay).Unix() {
		return model.ErrScheduleTooSoon
	}
	return nil
}

// Every outgoing RPC supports the same notification and date flags.
type sendRequest interface {
	SetScheduleDate(int)
	SetSilent(bool)
}

func (s *Store) scheduleRequest(e *outgoingEntry, req sendRequest, after time.Duration) (int, error) {
	req.SetSilent(e.Request.Silent)
	when := e.Request.Schedule
	if when.IsZero() {
		date := s.laterDate(e, after)
		if date != 0 {
			s.scheduled.mu.Lock()
			s.scheduled.awaiting = e.Peer.key()
			s.scheduled.mu.Unlock()
			req.SetScheduleDate(date)
		}
		return date, nil
	}
	if err := s.checkSchedule(e.Peer, when); err != nil {
		return 0, err
	}
	if when.Repeat != 0 {
		repeating, ok := req.(interface{ SetScheduleRepeatPeriod(int) })
		if !ok {
			return 0, errors.New("this message cannot repeat")
		}
		repeating.SetScheduleRepeatPeriod(int(when.Repeat / time.Second))
	}
	date := scheduleDate(when)
	req.SetScheduleDate(date)
	return date, nil
}

// EditScheduledMessage always sends schedule_date. Without it the same
// numeric ID could address an unrelated message in ordinary history.
func (s *Store) EditScheduledMessage(ctx context.Context, chat int64, id model.ScheduledID, edit model.ScheduledEdit) error {
	if id < 0 && edit.Text == nil {
		return s.rescheduleOutgoing(chat, id, edit.Schedule)
	}
	return s.editScheduled(ctx, chat, id, edit, nil)
}

// editScheduled is EditScheduledMessage, and gives the message media, unless
// nil.
func (s *Store) editScheduled(ctx context.Context, chat int64, id model.ScheduledID, edit model.ScheduledEdit, media tg.InputMediaClass) error {
	if id <= 0 {
		return model.ErrEditForbidden
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, s.realChat(chat))
	if err != nil {
		return err
	}
	defer done()
	items, err := s.ScheduledMessages(ctx, chat)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ID != id {
			continue
		}
		when := edit.Schedule
		if when.IsZero() {
			when = item.Schedule
		}
		if err := when.Validate(1); err != nil {
			return err
		}
		if when.IsZero() {
			return model.ErrEditForbidden
		}
		if err := s.checkSchedule(peer, when); err != nil {
			return err
		}
		req := &tg.MessagesEditMessageRequest{Peer: peer.input(), ID: int(id)}
		req.SetScheduleDate(scheduleDate(when))
		if when.Repeat != 0 || item.Schedule.Repeat != 0 {
			req.SetScheduleRepeatPeriod(int(when.Repeat / time.Second))
		}
		// Local emoji stay on this device, as in an edit of the history.
		projection := outgoingEntry{LocalEmoji: edit.Text != nil && s.local().Media && !s.Premium().Active && !s.savedChat(peer.key())}
		if edit.Text != nil {
			if err := model.CheckEdit(item.Message, *edit.Text); err != nil && (media == nil || !errors.Is(err, model.ErrMessageEmpty)) {
				return err
			}
			if projection.LocalEmoji {
				projection.EmojiLocal = s.localEmojiKinds(ctx, peer.key(), edit.Entities)
			}
			req.SetMessage(*edit.Text)
			req.SetEntities(inputEntities(projection.wireEntities(edit.Entities)))
		}
		if media != nil {
			req.SetMedia(media)
		}
		res, err := api.MessagesEditMessage(ctx, req)
		if err != nil && !(projection.LocalEmoji && tgerr.Is(err, "MESSAGE_NOT_MODIFIED")) {
			return editError(err)
		}
		if projection.LocalEmoji {
			if err := s.keepScheduledEmoji(ctx, peer.key(), int(id), *edit.Text, projection.localEmojiEntities(edit.Entities)); err != nil {
				return err
			}
			s.scheduled.revision.Add(1)
			s.changed()
		}
		if err != nil {
			return nil
		}
		if item.Message.GroupedID != 0 && !edit.Schedule.IsZero() {
			// Telegram moves the whole album by one of its messages, as
			// Telegram Desktop asks it to. The queue is read whole, for the
			// album not to come apart until the last of them is told.
			if err := s.RefreshScheduledMessages(ctx, chat); err == nil {
				return nil
			}
		}
		return s.Handle(ctx, res)
	}
	return model.ErrEditForbidden
}

// rescheduleOutgoing gives the failed request that has message id another
// date, and sends it again. The date is that of all the request's messages.
func (s *Store) rescheduleOutgoing(chat int64, id model.ScheduledID, when model.Schedule) error {
	q := &s.outbox
	key, err := func() (model.MessageKey, error) {
		q.mu.Lock()
		defer q.mu.Unlock()
		for _, e := range q.entries {
			if e.Chat != chat || e.Error == "" || e.Request.Schedule.IsZero() {
				continue
			}
			for _, p := range e.pending {
				if p.msg.Key.MessageID != model.MessageID(id) {
					continue
				}
				if when.IsZero() || when.Repeat != 0 && e.Request.InlineChoice() != nil {
					return model.MessageKey{}, model.ErrEditForbidden
				}
				if err := when.Validate(len(e.pending)); err != nil {
					return model.MessageKey{}, err
				}
				if err := s.checkSchedule(e.Peer, when); err != nil {
					return model.MessageKey{}, err
				}
				e.Request.Schedule = when
				return p.msg.Key, nil
			}
		}
		return model.MessageKey{}, model.ErrEditForbidden
	}()
	if err != nil {
		return err
	}
	// It saves the request, with its new date.
	s.RetryOutgoing(key)
	return nil
}

func (s *Store) SendScheduledMessages(ctx context.Context, chat int64, ids []model.ScheduledID) error {
	return s.finishScheduled(ctx, chat, ids, true)
}

func (s *Store) DeleteScheduledMessages(ctx context.Context, chat int64, ids []model.ScheduledID) error {
	return s.finishScheduled(ctx, chat, ids, false)
}

func (s *Store) finishScheduled(ctx context.Context, chat int64, ids []model.ScheduledID, send bool) error {
	if _, err := scheduledIDs(ids); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, s.realChat(chat))
	if err != nil {
		return err
	}
	defer done()
	items, err := s.ScheduledMessages(ctx, chat)
	if err != nil {
		return err
	}
	wanted, err := model.ScheduledSelection(items, ids)
	if err != nil {
		return err
	}
	var selected []int
	for _, item := range items {
		if wanted[item.ID] {
			selected = append(selected, int(item.ID))
		}
	}
	var res tg.UpdatesClass
	if send {
		res, err = api.MessagesSendScheduledMessages(ctx, &tg.MessagesSendScheduledMessagesRequest{Peer: peer.input(), ID: selected})
	} else {
		res, err = api.MessagesDeleteScheduledMessages(ctx, &tg.MessagesDeleteScheduledMessagesRequest{Peer: peer.input(), ID: selected})
	}
	if err != nil {
		return err
	}
	return s.Handle(ctx, res)
}
