// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"time"

	"github.com/gotd/td/tg"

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
		return errors.New("the scheduled time is less than ten seconds away")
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
		if edit.Text != nil {
			if err := model.CheckEdit(item.Message, *edit.Text); err != nil {
				return err
			}
			req.SetMessage(*edit.Text)
			req.SetEntities(inputEntities(edit.Entities))
		}
		res, err := api.MessagesEditMessage(ctx, req)
		if err != nil {
			return editError(err)
		}
		return s.Handle(ctx, res)
	}
	return model.ErrEditForbidden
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
