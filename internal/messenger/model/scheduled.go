// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"
)

// MinScheduleDelay is Telegram's minimum lead time. A shorter delay
// turns a scheduled request into an immediate send.
const MinScheduleDelay = 10 * time.Second

// ErrScheduleTooSoon is why a request is refused whose date has passed or is
// closer than MinScheduleDelay: it needs another date, not another attempt.
var ErrScheduleTooSoon = errors.New("the scheduled time is less than ten seconds away")

// Schedule is the user's choice. Its zero value leaves delivery to the
// normal send path, including the short delay of Ghost.SendLater.
type Schedule struct {
	At         time.Time     `json:",omitzero"`
	WhenOnline bool          `json:",omitempty"`
	Repeat     time.Duration `json:",omitempty"`
}

func (s Schedule) IsZero() bool { return s == (Schedule{}) }

// Validate checks a request for count messages. The server clock, the
// recipient's privacy and Premium are checked at send time, never on a
// cached message: it may have fallen due while the client was offline.
func (s Schedule) Validate(count int) error {
	if s.IsZero() {
		return nil
	}
	if s.WhenOnline {
		if !s.At.IsZero() || s.Repeat != 0 {
			return errors.New("send when online takes no date or repeat period")
		}
		return nil
	}
	// 0x7ffffffe is Telegram's special date for send when online.
	if s.At.Unix() <= 0 || s.At.Unix() >= 0x7ffffffe {
		return errors.New("invalid scheduled date")
	}
	if s.Repeat != 0 && (count != 1 || s.Repeat < 0 || s.Repeat%time.Second != 0 || s.Repeat/time.Second > 0x7fffffff) {
		return errors.New("invalid repeat period or message count")
	}
	return nil
}

// ScheduledID belongs to one peer's schedule queue. A history message
// with the same number is unrelated, even in the same peer. A negative
// ID identifies a local request Telegram has not taken: it may be cancelled,
// and a failed one retried or given another schedule.
type ScheduledID int

// ScheduledMessage keeps the content for display and the queue identity
// apart. Message.Key names the account and peer; its MessageID is zero.
// Replies and topic roots still refer to ordinary history messages.
type ScheduledMessage struct {
	ID       ScheduledID
	Schedule Schedule
	Message  Message
}

// SortScheduled puts dated messages first, then those waiting for the
// recipient to come online. Equal dates keep the order of the queue IDs,
// then that of the local requests, whose negative IDs go down.
func SortScheduled(messages []ScheduledMessage) {
	slices.SortFunc(messages, func(a, b ScheduledMessage) int {
		if a.Schedule.WhenOnline != b.Schedule.WhenOnline {
			if a.Schedule.WhenOnline {
				return 1
			}
			return -1
		}
		if byDate := a.Schedule.At.Compare(b.Schedule.At); byDate != 0 {
			return byDate
		}
		if a.ID < 0 || b.ID < 0 {
			return cmp.Compare(b.ID, a.ID)
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

// ScheduledEdit changes the date, the text (including a caption), or
// both. A zero schedule keeps the previous one. Nil Text leaves the text
// and its entities alone, while an empty string clears a caption.
type ScheduledEdit struct {
	Schedule Schedule
	Text     *string
	Entities []Entity
}

// ScheduledMessagesStore manages a peer's server queue. A read works
// offline. Refresh asks for the entire peer, or just the IDs given.
// Actions take queue IDs even when the chat is a topic of a forum.
type ScheduledMessagesStore interface {
	// ScheduledRevision changes after a queue is updated in the cache, and
	// as local requests come, fail and go.
	ScheduledRevision() uint64
	ScheduledMessages(ctx context.Context, chat int64) ([]ScheduledMessage, error)
	RefreshScheduledMessages(ctx context.Context, chat int64, ids ...ScheduledID) error
	SendScheduledMessages(ctx context.Context, chat int64, ids []ScheduledID) error
	DeleteScheduledMessages(ctx context.Context, chat int64, ids []ScheduledID) error
	// EditScheduledMessage moves the whole album of the message to another
	// date, and changes the text of the message alone. It takes the negative ID of a failed local request
	// too, for a new schedule only: the request is then sent again.
	EditScheduledMessage(ctx context.Context, chat int64, id ScheduledID, edit ScheduledEdit) error
}

// ScheduledSelection checks the whole selection before sending or
// deleting any of it. A different device may have changed the queue.
func ScheduledSelection(queue []ScheduledMessage, ids []ScheduledID) (map[ScheduledID]bool, error) {
	want := make(map[ScheduledID]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	found := 0
	for _, m := range queue {
		if want[m.ID] {
			found++
		}
	}
	if len(want) != found {
		return nil, errors.New("scheduled message unavailable")
	}
	return want, nil
}
