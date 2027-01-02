// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/crash"
)

// Telegram answers too many channels.getFullChannel with FLOOD_WAIT, and
// much of the client reads it: the rights, the theme, the reactions, the
// profile, the management. All of them ask through fullChannel, as Telegram
// Desktop does through ApiWrap::requestFullPeer: one request for a channel at
// a time, whose answer serves who asks within fullChannelFresh of it.
const (
	// fullChannelFresh is kUpdateFullPeerTimeout of Telegram Desktop.
	fullChannelFresh = 5 * time.Second
	// fullChannelSitOut is the longest FLOOD_WAIT a request sits out, well
	// within requestTimeout. A longer one is told to who asked.
	fullChannelSitOut = 10 * time.Second
)

// refreshDelay gathers the updates of a channel that come together, as those
// of a page saved field by field, into one request.
var refreshDelay = 500 * time.Millisecond

type fullChannels struct {
	mu sync.Mutex
	// asked are the requests on their way and the answers still fresh, by
	// chat.
	asked map[int64]*fullChannelAnswer
	// flood is when Telegram lets the method be called again.
	flood time.Time
	// refreshing are the chats refreshShown is to read.
	refreshing map[int64]bool
}

type fullChannelAnswer struct {
	done chan struct{} // Closed once the rest is set.
	at   time.Time
	full *tg.MessagesChatFull
	err  error
}

// drop makes the next request for chat ask Telegram, as the channel changed.
// Who waits for an answer already gets the one on its way.
func (f *fullChannels) drop(chat int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.asked, chat)
}

// fullChannel is channels.getFullChannel. The answer is shared: it is only to
// be read.
func (s *Store) fullChannel(ctx context.Context, api *tg.Client, channel *tg.InputChannel) (*tg.MessagesChatFull, error) {
	return s.askFullChannel(ctx, api, channel, false)
}

// freshFullChannel is fullChannel asked after the call, for what is decided by
// the answer.
func (s *Store) freshFullChannel(ctx context.Context, api *tg.Client, channel *tg.InputChannel) (*tg.MessagesChatFull, error) {
	return s.askFullChannel(ctx, api, channel, true)
}

func (s *Store) askFullChannel(ctx context.Context, api *tg.Client, channel *tg.InputChannel, fresh bool) (*tg.MessagesChatFull, error) {
	chat := peerID(&tg.PeerChannel{ChannelID: channel.ChannelID})
	f := &s.fullChannels
	f.mu.Lock()
	for id, a := range f.asked {
		if !a.at.IsZero() && time.Since(a.at) >= fullChannelFresh {
			delete(f.asked, id)
		}
	}
	a := f.asked[chat]
	if a == nil || fresh {
		a = &fullChannelAnswer{done: make(chan struct{})}
		if f.asked == nil {
			f.asked = map[int64]*fullChannelAnswer{}
		}
		f.asked[chat] = a
		f.mu.Unlock()
		s.startFullChannel(api, channel, chat, a)
	} else {
		f.mu.Unlock()
	}
	select {
	case <-a.done:
		return a.full, a.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// startFullChannel asks for a on the store's context: who asked first may
// leave while others wait.
func (s *Store) startFullChannel(api *tg.Client, channel *tg.InputChannel, chat int64, a *fullChannelAnswer) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		s.finishFullChannel(chat, a, nil, errNotConnected)
		return
	}
	parent := c.ctx
	if parent == nil {
		parent = context.Background()
	}
	c.wg.Go(func() {
		defer crash.Recover("full channel", func(e *crash.Panic) { s.finishFullChannel(chat, a, nil, e) })
		ctx, cancel := context.WithTimeout(parent, requestTimeout)
		defer cancel()
		full, err := s.requestFullChannel(ctx, api, channel)
		s.finishFullChannel(chat, a, full, err)
	})
}

func (s *Store) finishFullChannel(chat int64, a *fullChannelAnswer, full *tg.MessagesChatFull, err error) {
	f := &s.fullChannels
	f.mu.Lock()
	defer f.mu.Unlock()
	a.at, a.full, a.err = time.Now(), full, err
	if f.asked[chat] == a {
		if err != nil {
			delete(f.asked, chat)
		} else if ch, ok := full.FullChat.(*tg.ChannelFull); ok {
			// Read by the message menu and the translation bar later.
			available, _ := ch.GetAvailableReactions()
			s.reactions.setAllowed(chat, allowedReactions(available))
			s.chatTranslations.learn(chat, ch.TranslationsDisabled)
		}
	}
	close(a.done)
}

// requestFullChannel asks Telegram, once the FLOOD_WAIT it named has passed.
func (s *Store) requestFullChannel(ctx context.Context, api *tg.Client, channel *tg.InputChannel) (*tg.MessagesChatFull, error) {
	f := &s.fullChannels
	for again := false; ; again = true {
		f.mu.Lock()
		wait := time.Until(f.flood)
		f.mu.Unlock()
		if wait > fullChannelSitOut {
			return nil, tgerr.New(420, fmt.Sprintf("FLOOD_WAIT_%d", int((wait+time.Second-1)/time.Second)))
		}
		if wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		full, err := api.ChannelsGetFullChannel(ctx, channel)
		named, flood := tgerr.AsFloodWait(err)
		if flood {
			f.mu.Lock()
			if until := time.Now().Add(named); until.After(f.flood) {
				f.flood = until
			}
			f.mu.Unlock()
		}
		if !flood || again || named > fullChannelSitOut {
			return full, err
		}
	}
}

// refreshShown reads chat again after an update, if a window shows it. Any
// other is read when it is opened: Telegram tells of every channel the account
// is in, and asking for each is what it answers with FLOOD_WAIT.
func (s *Store) refreshShown(chat int64) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing || !c.watch.shown(chat) {
		return
	}
	f := &s.fullChannels
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refreshing[chat] {
		return
	}
	if f.refreshing == nil {
		f.refreshing = map[int64]bool{}
	}
	f.refreshing[chat] = true
	ctx := c.ctx
	c.wg.Go(func() {
		defer crash.Recover("send permissions", nil)
		select {
		case <-time.After(refreshDelay):
		case <-ctx.Done():
		}
		f.mu.Lock()
		delete(f.refreshing, chat)
		f.mu.Unlock()
		if ctx.Err() == nil {
			_ = s.RefreshSendPermissions(ctx, chat)
		}
	})
}
