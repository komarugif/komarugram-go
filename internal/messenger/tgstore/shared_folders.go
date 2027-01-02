// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"komarugram/internal/messenger/model"
)

// Share polling deadlines across the account's windows. Only background
// requests take this lock; switching the visible tab never waits for Telegram.
type folderOffers struct {
	sync.Mutex
	byID map[int64]folderOffer
}
type folderOffer struct {
	verify  bool // A previous join may have reached Telegram despite a transport error.
	changed chan struct{}
	peers   []model.FolderInvitePeer
	next    time.Time
	err     error
}

// Called under the account's offers lock.
func (o *folderOffers) forget(id int64) {
	if old, ok := o.byID[id]; ok {
		close(old.changed)
		delete(o.byID, id)
	}
}

// An invite only describes its own peers. Merge it into an existing poll
// snapshot without dropping offers from other links or moving the next poll.
func (s *Store) updateOfferFromInvite(inv model.FolderInvite) {
	if s.folderOffers.mergeInvite(inv) {
		s.changed()
	}
}

func (o *folderOffers) mergeInvite(inv model.FolderInvite) bool {
	o.Lock()
	defer o.Unlock()
	entry, ok := o.byID[inv.Folder.ID]
	if !ok {
		return false
	} // The first visit will fetch the full folder.
	byID := make(map[int64]model.FolderInvitePeer, len(inv.Peers))
	for _, p := range inv.Peers {
		byID[p.Chat.ID] = p
	}
	rows := make([]model.FolderInvitePeer, 0, len(entry.peers))
	for _, old := range entry.peers {
		p, known := byID[old.Chat.ID]
		if !known {
			rows = append(rows, old)
			continue
		}
		delete(byID, old.Chat.ID)
		if !p.Already && !inv.Folder.Contains(p.Chat) {
			rows = append(rows, p)
		}
	}
	for _, p := range inv.Peers {
		if _, newPeer := byID[p.Chat.ID]; newPeer && !p.Already && !inv.Folder.Contains(p.Chat) {
			rows = append(rows, p)
		}
	}
	if slices.EqualFunc(rows, entry.peers, func(a, b model.FolderInvitePeer) bool { return reflect.DeepEqual(a, b) }) && entry.err == nil {
		return false
	}
	o.forget(inv.Folder.ID)
	entry.peers, entry.err, entry.changed = rows, nil, make(chan struct{})
	o.byID[inv.Folder.ID] = entry
	return true
}

func (s *Store) CheckFolderUpdates(ctx context.Context, f model.Folder) (model.FolderUpdates, error) {
	var out model.FolderUpdates
	if !f.Shared || f.ID == 0 {
		return out, model.ErrFolderConflict
	}
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return out, err
	}
	defer done()
	o := &s.folderOffers
	o.Lock()
	defer o.Unlock()
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if entry, ok := o.byID[f.ID]; ok && time.Until(entry.next) > 0 {
		// Another device may already have added a peer since the last poll.
		if slices.ContainsFunc(entry.peers, func(p model.FolderInvitePeer) bool { return f.Contains(p.Chat) }) {
			entry.peers = slices.DeleteFunc(slices.Clone(entry.peers), func(p model.FolderInvitePeer) bool { return f.Contains(p.Chat) })
			o.byID[f.ID] = entry
		}
		return model.FolderUpdates{Peers: entry.peers, CheckAfter: time.Until(entry.next), Changed: entry.changed}, entry.err
	}
	res, err := api.ChatlistsGetChatlistUpdates(ctx, linkFilter(f))
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	s.mu.RLock()
	period := s.folderUpdatePeriod
	s.mu.RUnlock()
	if period <= 0 {
		period = time.Hour
	}
	if wait, ok := tgerr.AsFloodWait(err); ok {
		period = max(period, wait)
	}
	if err == nil {
		s.rememberPeers(res.Users, res.Chats)
		out.Peers = s.invitePeers(res.MissingPeers, nil)
	}
	out.CheckAfter = period
	if o.byID == nil {
		o.byID = map[int64]folderOffer{}
	}
	for id := range o.byID {
		if !slices.ContainsFunc(s.allFolders(), func(folder model.Folder) bool { return folder.Shared && folder.ID == id }) {
			o.forget(id)
		}
	}
	o.forget(f.ID)
	changed := make(chan struct{})
	out.Changed = changed
	o.byID[f.ID] = folderOffer{peers: out.Peers, next: time.Now().Add(period), err: err, changed: changed}
	return out, err
}

func (s *Store) ApplyFolderUpdates(ctx context.Context, f model.Folder, ids []int64) error {
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return err
	}
	defer done()
	o := &s.folderOffers
	o.Lock()
	defer o.Unlock()
	offer, ok := o.byID[f.ID]
	if offer.verify {
		if err := s.loadDialogFilters(ctx, api, s.Me().ID); err != nil {
			return err
		}
		offer.verify = false
		o.byID[f.ID] = offer
	}
	if !ok || offer.err != nil || !slices.ContainsFunc(s.allFolders(), func(cur model.Folder) bool { return cur.SameRules(f) }) {
		return model.ErrFolderConflict
	}
	if len(ids) == 0 {
		ok, err := api.ChatlistsHideChatlistUpdates(ctx, linkFilter(f))
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("Telegram refused to dismiss the folder update")
		}
	} else {
		allowed := map[int64]bool{}
		for _, row := range offer.peers {
			allowed[row.Chat.ID] = row.Selectable()
		}
		var peers []tg.InputPeerClass
		s.history.mu.Lock()
		for _, id := range ids {
			p := s.history.peers[id]
			if !allowed[id] || !validInvitePeer(p) {
				s.history.mu.Unlock()
				return model.ErrChatInaccessible
			}
			delete(allowed, id)
			peers = append(peers, p.input())
		}
		s.history.mu.Unlock()
		u, err := api.ChatlistsJoinChatlistUpdates(ctx, &tg.ChatlistsJoinChatlistUpdatesRequest{Chatlist: linkFilter(f), Peers: peers})
		if err != nil {
			if _, rpc := tgerr.As(err); !rpc {
				offer.verify = true
				o.byID[f.ID] = offer
			}
			return folderInviteError(err)
		}
		o.forget(f.ID)
		if err = s.Handle(ctx, u); err != nil {
			return errors.Join(model.ErrSharedFolderSync, err)
		}
		s.addMissingDialogs(ids)
		_, err = s.inviteFolder(ctx, api, f.ID, ids)
		if err != nil {
			return errors.Join(model.ErrSharedFolderSync, err)
		}
	}
	o.forget(f.ID)
	offer.changed = make(chan struct{})
	offer.peers = nil
	o.byID[f.ID] = offer
	s.changed()
	return nil
}

// Verify the server's current definition, including outstanding invitations,
// before a destructive request. Use its exact input peers even off screen.
func (s *Store) leaveInputsLocked(ctx context.Context, f model.Folder) ([]tg.InputPeerClass, error) {
	if !f.Shared || f.ID <= 0 {
		return nil, model.ErrFolderConflict
	}
	_, self, filters, err := s.filtersForEdit(ctx)
	if err != nil {
		return nil, err
	}
	i, peers, err := linkFilterPeers(filters.Filters, f)
	if err != nil {
		return nil, err
	}
	live, _ := dialogFolder(self, filters.Filters[i], nil)
	if !live.SameRules(f) || live.HasMyInvites != f.HasMyInvites {
		return nil, model.ErrFolderConflict
	}
	return peers, nil
}

func (s *Store) FolderLeaveChoices(ctx context.Context, f model.Folder) (model.FolderLeaveChoices, error) {
	var out model.FolderLeaveChoices
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return out, err
	}
	defer done()
	inputs, err := func() ([]tg.InputPeerClass, error) {
		s.filterLoad.Lock()
		defer s.filterLoad.Unlock()
		return s.leaveInputsLocked(ctx, f)
	}()
	if err != nil {
		return out, err
	}
	suggested, err := api.ChatlistsGetLeaveChatlistSuggestions(ctx, linkFilter(f))
	if err != nil {
		return out, err
	}
	var unknown []tg.InputPeerClass
	for _, p := range inputs {
		id := inputPeerID(p, 0)
		if id < 0 && !s.Membership(id).Known {
			unknown = append(unknown, p)
		}
	}
	if err = fetchFolderChats(ctx, api, unknown, func(chats []tg.ChatClass) { s.rememberPeers(nil, chats) }); err != nil {
		return out, err
	}
	suggest := map[int64]bool{}
	for _, p := range suggested {
		suggest[peerID(p)] = true
	}
	seen := map[int64]bool{}
	for _, p := range inputs {
		id := inputPeerID(p, 0)
		if id >= 0 || seen[id] {
			continue
		}
		seen[id] = true
		member := s.Membership(id)
		if !member.Known || member.Left {
			continue
		}
		c := s.chatFor(id, nil)
		out.Peers = append(out.Peers, model.FolderInvitePeer{Chat: c})
		if suggest[id] {
			out.Suggested = append(out.Suggested, id)
		}
	}
	return out, nil
}

func (s *Store) LeaveSharedFolder(ctx context.Context, f model.Folder, ids []int64) error {
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return err
	}
	defer done()
	u, err := func() (tg.UpdatesClass, error) {
		s.filterLoad.Lock()
		defer s.filterLoad.Unlock()
		inputs, err := s.leaveInputsLocked(ctx, f)
		if err != nil {
			return nil, err
		}
		allowed := map[int64]tg.InputPeerClass{}
		for _, p := range inputs {
			if id := inputPeerID(p, 0); id < 0 {
				allowed[id] = p
			}
		}
		peers := make([]tg.InputPeerClass, 0, len(ids))
		for _, id := range ids {
			p := allowed[id]
			if p == nil {
				return nil, model.ErrFolderConflict
			}
			peers = append(peers, p)
			delete(allowed, id)
		}
		return api.ChatlistsLeaveChatlist(ctx, &tg.ChatlistsLeaveChatlistRequest{Chatlist: linkFilter(f), Peers: peers})
	}()
	if err != nil {
		return err
	}
	s.folderOffers.Lock()
	s.folderOffers.forget(f.ID)
	s.folderOffers.Unlock()
	err = s.Handle(ctx, u)
	if len(ids) > 0 {
		left := make(map[int64]bool, len(ids))
		s.history.mu.Lock()
		for _, id := range ids {
			left[id] = true
			if p, ok := s.history.peers[id]; ok {
				p.Rights.Left, p.Rights.Muted = true, true
				s.history.setPeer(id, p)
			}
		}
		s.history.mu.Unlock()
		s.publish(func() {
			s.chats = slices.DeleteFunc(slices.Clone(s.chats), func(c model.Chat) bool { return left[c.ID] })
		})
		err = errors.Join(err, ifRoom(s.persistDialogs(ctx)))
	}
	if slices.ContainsFunc(s.allFolders(), func(cur model.Folder) bool { return cur.ID == f.ID }) {
		err = errors.Join(err, s.loadDialogFilters(ctx, api, s.Me().ID))
	}
	if err != nil {
		return errors.Join(model.ErrSharedFolderSync, err)
	}
	return nil
}
