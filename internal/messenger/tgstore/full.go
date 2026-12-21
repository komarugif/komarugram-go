// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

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

// noRoom reports whether err is of a write the disk had no room for, or one
// the cache failed otherwise (unkept): what it was of is shown all the same,
// as on a full disk, and Telegram tells of it again.
func noRoom(err error) bool {
	return errors.Is(err, historycache.ErrFull) || errors.Is(err, errUnkept)
}

// errUnkept is a write of a copy of what Telegram has that the cache failed,
// as unkept tells of it.
var errUnkept = errors.New("tgstore: not kept")

// unkept is err of the cache, writing a copy of what Telegram has, or reading
// what may be asked of Telegram instead: one noRoom takes, the failure logged,
// as on a full disk. A cancel is left as it is. A history whose cache a build
// of before or after changed, or that fails otherwise, is read from Telegram,
// as one that has no room: it failed on every page.
func (s *Store) unkept(op string, err error) error {
	if err == nil || noRoom(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, historycache.ErrCut) {
		return err
	}
	s.cacheFaults.tell(op, err)
	return fmt.Errorf("%w: %w", errUnkept, err)
}

// ifRoom is err, but nil for a copy of what Telegram has that the disk had
// no room for.
func ifRoom(err error) error {
	if noRoom(err) {
		return nil
	}
	return err
}

// spare is err of the cache, reading or writing what Telegram has or what can
// be made again, when the caller is to go on without the cache: nil, the
// failure logged, but for a cancel. A medium that came is shown whether or not
// it was kept: a database an older or a newer build changed, or one that
// fails otherwise, hid every attachment and sticker that did not download.
func (s *Store) spare(op string, err error) error {
	return ifRoom(s.unkept(op, err))
}

// cacheFaults tells of each kind of failure of the cache at most once a
// minute: a broken table fails each medium shown.
type cacheFaults struct {
	mu   sync.Mutex
	told map[string]time.Time
}

func (f *cacheFaults) tell(op string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.told == nil {
		f.told = map[string]time.Time{}
	}
	if time.Since(f.told[op]) < time.Minute {
		return
	}
	f.told[op] = time.Now()
	log.Printf("tgstore: the cache failed to %s, which goes on without it: %v", op, err)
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
