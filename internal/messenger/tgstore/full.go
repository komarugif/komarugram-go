// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"

	"github.com/gotd/td/telegram/updates"

	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/historylog"
	"komarugram/internal/messenger/model"
)

// On a full disk what Telegram sends is shown all the same: the cache is a
// copy of it, not a gate. What the cache then lacks it must not vouch for:
//   - the live span of a chat ends with a message not kept (missed), or the
//     next one kept would join over it, and the history would show a hole
//     as whole;
//   - the chain of what was not kept ends, as an edit or a deletion the
//     cache does not know of leaves its message as it was;
//   - the state of the updates kept stays before what was missed (held), so
//     that Telegram tells of it again after a reconnection or a restart.
//
// What the user made here, and Telegram has no copy of, is not of these:
// that it is not kept is an error they are told.

// noRoom reports whether err is of a write the disk had no room for.
func noRoom(err error) bool { return errors.Is(err, historycache.ErrFull) }

// ifRoom is err, but nil for a copy of what Telegram has that the disk had
// no room for.
func ifRoom(err error) error {
	if noRoom(err) {
		return nil
	}
	return err
}

// missed notes that the cache lacks what an update brought to chat, a
// channel's, or 0 for the chats whose updates share one sequence.
func (s *Store) missed(chat int64) {
	if !channelChat(chat) {
		chat = 0
	}
	s.history.held.Store(true)
	s.endLive(chat)
}

// missedMessages is missed for the chats of msgs.
func (s *Store) missedMessages(msgs []model.Message) {
	told := map[int64]bool{}
	for _, m := range msgs {
		chat := m.Key.ChatID
		if !channelChat(chat) {
			chat = 0
		}
		if !told[chat] {
			told[chat] = true
			s.missed(chat)
		}
	}
}

// diskChanged is told by the cache when its writes start to find no room,
// and when they find it again: the dialogs, and the histories open, are
// read again then, for the cache to have them.
func (s *Store) diskChanged(full bool) {
	s.diskFull.Store(full)
	if !full && s.history.held.Load() {
		historylog.Printf("the disk has room again: dialogs and histories read again")
		s.reloadDialogs()
	}
	s.changed()
}

// DiskFull implements model.DiskState.
func (s *Store) DiskFull() bool { return s.diskFull.Load() }

// The state of the updates stays as it was kept once one of them was not.

func (l lazyChannels) SetState(ctx context.Context, id int64, state updates.State) error {
	return l.keep(func() error { return l.Cache.SetState(ctx, id, state) })
}

func (l lazyChannels) SetPts(ctx context.Context, id int64, v int) error {
	return l.keep(func() error { return l.Cache.SetPts(ctx, id, v) })
}

func (l lazyChannels) SetQts(ctx context.Context, id int64, v int) error {
	return l.keep(func() error { return l.Cache.SetQts(ctx, id, v) })
}

func (l lazyChannels) SetDate(ctx context.Context, id int64, v int) error {
	return l.keep(func() error { return l.Cache.SetDate(ctx, id, v) })
}

func (l lazyChannels) SetSeq(ctx context.Context, id int64, v int) error {
	return l.keep(func() error { return l.Cache.SetSeq(ctx, id, v) })
}

func (l lazyChannels) SetDateSeq(ctx context.Context, id int64, date, seq int) error {
	return l.keep(func() error { return l.Cache.SetDateSeq(ctx, id, date, seq) })
}

func (l lazyChannels) SetChannelPts(ctx context.Context, user, channel int64, v int) error {
	return l.keep(func() error { return l.Cache.SetChannelPts(ctx, user, channel, v) })
}

func (l lazyChannels) keep(write func() error) error {
	if l.held.Load() {
		return nil
	}
	return write()
}

var _ updates.StateStorage = lazyChannels{}
