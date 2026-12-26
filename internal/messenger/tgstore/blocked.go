// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// blockedPage is how many blocked peers a page of contacts.getBlocked has.
const blockedPage = 100

// serviceUser is Telegram's own account, which cannot be blocked, as its chats
// of replies and of verification codes cannot (Telegram Desktop's
// isServiceUser, isRepliesChat, isVerifyCodes).
const (
	serviceUser   = 777000
	repliesUser   = 1271266957
	verifyingUser = 489000
)

// blockedState is the account's blocked peers, loaded once and kept up to
// date by UpdatePeerBlocked.
type blockedState struct {
	mu    sync.Mutex
	peers map[int64]bool
	// order are the blocked, the last one first; phones, those of them the
	// list told.
	order   []int64
	phones  map[int64]string
	loading bool
	failed  bool
	retry   time.Time
}

// set blocks or unblocks peer in what is known. The caller holds mu.
func (b *blockedState) set(peer int64, blocked bool) {
	if b.peers == nil || b.peers[peer] == blocked {
		return
	}
	if !blocked {
		delete(b.peers, peer)
		b.order = slices.DeleteFunc(slices.Clone(b.order), func(id int64) bool { return id == peer })
		return
	}
	b.peers[peer] = true
	b.order = append([]int64{peer}, b.order...)
}

// Blocked implements model.BlockedSource.
func (s *Store) Blocked(peer int64) bool {
	b := &s.blocked
	b.mu.Lock()
	defer b.mu.Unlock()
	s.askBlocked()
	return b.peers[peer]
}

// askBlocked starts loading the list when it is not known. The caller holds
// s.blocked.mu.
func (s *Store) askBlocked() {
	b := &s.blocked
	if b.peers != nil || b.loading || !time.Now().After(b.retry) {
		return
	}
	b.loading = s.goBlocked()
	if !b.loading {
		b.retry = time.Now().Add(time.Second)
	}
}

func (s *Store) goBlocked() bool {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	api, ctx := c.api, c.ctx
	if api == nil || c.closing {
		return false
	}
	c.wg.Go(func() {
		defer crash.Recover("blocked peers", func(*crash.Panic) { s.blockedFailed() })
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		s.loadBlocked(ctx, api)
	})
	return true
}

func (s *Store) blockedFailed() {
	b := &s.blocked
	b.mu.Lock()
	b.loading, b.failed, b.retry = false, true, time.Now().Add(lookupRetry)
	b.mu.Unlock()
	s.changed()
}

// loadBlocked reads every page of contacts.getBlocked.
func (s *Store) loadBlocked(ctx context.Context, api *tg.Client) {
	peers, phones := map[int64]bool{}, map[int64]string{}
	var order []int64
	for offset := 0; ; offset += blockedPage {
		res, err := api.ContactsGetBlocked(ctx, &tg.ContactsGetBlockedRequest{Offset: offset, Limit: blockedPage})
		if err != nil {
			s.blockedFailed()
			return
		}
		var page []tg.PeerBlocked
		var users []tg.UserClass
		switch res := res.(type) {
		case *tg.ContactsBlocked:
			page, users = res.Blocked, res.Users
			s.rememberPeers(res.Users, res.Chats)
		case *tg.ContactsBlockedSlice:
			page, users = res.Blocked, res.Users
			s.rememberPeers(res.Users, res.Chats)
		}
		for _, u := range users {
			if u, ok := u.(*tg.User); ok && u.Phone != "" {
				phones[peerID(&tg.PeerUser{UserID: u.ID})] = "+" + u.Phone
			}
		}
		for _, p := range page {
			if id := peerID(p.PeerID); !peers[id] {
				peers[id] = true
				order = append(order, id)
			}
		}
		if len(page) < blockedPage {
			break
		}
	}
	b := &s.blocked
	b.mu.Lock()
	b.peers, b.order, b.phones, b.loading, b.failed = peers, order, phones, false, false
	b.mu.Unlock()
	s.changed()
}

// ReloadBlocked implements model.Blocker. What is known stays until the list
// comes.
func (s *Store) ReloadBlocked() {
	b := &s.blocked
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.loading {
		b.loading = s.goBlocked()
		b.failed = !b.loading && b.peers == nil
	}
}

// BlockedPeers implements model.Blocker.
func (s *Store) BlockedPeers() model.BlockedList {
	b := &s.blocked
	b.mu.Lock()
	s.askBlocked()
	list := model.BlockedList{Loaded: b.peers != nil, Failed: b.failed && b.peers == nil}
	order, phones := b.order, b.phones
	b.mu.Unlock()
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range order {
		p := c.peers[id]
		one := model.BlockedPeer{Chat: model.Chat{ID: id, Kind: model.KindUser, Title: p.Name}, Phone: phones[id], Username: p.Username}
		switch {
		case p.Rights.Bot:
			one.Chat.Kind = model.KindBot
		case p.Kind == "channel" && p.Rights.Broadcast:
			one.Chat.Kind = model.KindChannel
		case p.Kind == "channel", p.Kind == "chat":
			one.Chat.Kind = model.KindGroup
		}
		list.Peers = append(list.Peers, one)
	}
	return list
}

// BlockRights implements model.Blocker, with the rules of Telegram Desktop's
// addBlockUser.
func (s *Store) BlockRights(peer int64) model.BlockRights {
	c := s.history
	c.mu.Lock()
	p, ok := c.peers[peer]
	c.mu.Unlock()
	// Rights.Muted is a deleted account's.
	if !ok || p.Kind != "user" || p.Rights.Self || p.Rights.Muted || p.ID == serviceUser || p.ID == repliesUser || p.ID == verifyingUser {
		return model.BlockRights{}
	}
	return model.BlockRights{Can: true, Blocked: s.Blocked(peer), Bot: p.Rights.Bot, Contact: p.Contact}
}

// SetBlocked implements model.Blocker with contacts.block and
// contacts.unblock.
func (s *Store) SetBlocked(ctx context.Context, peer int64, blocked bool) error {
	ctx, api, p, _, done, err := s.peerOperation(ctx, peer)
	if err != nil {
		return err
	}
	defer done()
	var ok bool
	if blocked {
		ok, err = api.ContactsBlock(ctx, &tg.ContactsBlockRequest{ID: p.input()})
	} else {
		ok, err = api.ContactsUnblock(ctx, &tg.ContactsUnblockRequest{ID: p.input()})
	}
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("Telegram refused the block")
	}
	b := &s.blocked
	b.mu.Lock()
	b.set(peer, blocked)
	b.mu.Unlock()
	s.changed()
	return nil
}

// applyBlocked follows UpdatePeerBlocked.
func (s *Store) applyBlocked(u *tg.UpdatePeerBlocked) {
	b := &s.blocked
	b.mu.Lock()
	defer b.mu.Unlock()
	b.set(peerID(u.PeerID), u.Blocked)
}

var _ model.Blocker = (*Store)(nil)
