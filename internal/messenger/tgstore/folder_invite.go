// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"slices"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func folderInviteError(err error) error {
	switch {
	case tgerr.Is(err, "INVITE_SLUG_EXPIRED", "INVITE_SLUG_EMPTY", "INVITE_HASH_EXPIRED", "INVITE_HASH_INVALID"):
		return model.ErrLinkNotFound
	case tgerr.Is(err, "CHATLISTS_TOO_MUCH"):
		return model.ErrSharedFolderLimit
	case tgerr.Is(err, "DIALOG_FILTERS_TOO_MUCH"):
		return model.ErrFolderLimit
	case tgerr.Is(err, "FILTER_INCLUDE_TOO_MUCH"):
		return model.ErrFolderPeerLimit
	case tgerr.Is(err, "CHANNELS_TOO_MUCH"):
		return model.ErrJoinedChannelLimit
	}
	return err
}

// inviteFolder also handles a link opened before the account loaded its filters.
func (s *Store) inviteFolder(ctx context.Context, api *tg.Client, id int64, added []int64) (model.Folder, error) {
	find := func() (model.Folder, bool) {
		for _, f := range s.allFolders() {
			if f.ID != id || !f.Shared {
				continue
			}
			missing := slices.ContainsFunc(added, func(peer int64) bool { return !f.Contains(model.Chat{ID: peer}) })
			if !missing {
				return f, true
			}
		}
		return model.Folder{}, false
	}
	if f, ok := find(); ok {
		return f, nil
	}
	if err := s.loadDialogFilters(ctx, api, s.Me().ID); err != nil {
		return model.Folder{}, err
	}
	if f, ok := find(); ok {
		return f, nil
	}
	return model.Folder{}, model.ErrLinkNotFound
}

func (s *Store) CheckFolderInvite(ctx context.Context, slug string) (model.FolderInvite, error) {
	var invite model.FolderInvite
	c := s.history
	c.mu.Lock()
	api, parent := c.api, c.ctx
	if api == nil || c.closing {
		c.mu.Unlock()
		return invite, errNotConnected
	}
	c.wg.Add(1)
	c.mu.Unlock()
	defer c.wg.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(parent, cancel)()
	res, err := api.ChatlistsCheckChatlistInvite(ctx, slug)
	if err != nil {
		return invite, folderInviteError(err)
	}
	var missing, already []tg.PeerClass
	switch r := res.(type) {
	case *tg.ChatlistsChatlistInvite:
		s.rememberPeers(r.Users, r.Chats)
		invite.Folder = model.Folder{Title: r.Title.Text, TitleEntities: convertEntities(r.Title.Entities), Emoticon: r.Emoticon, TitleNoAnimate: r.TitleNoanimate, Shared: true}
		missing = r.Peers
	case *tg.ChatlistsChatlistInviteAlready:
		s.rememberPeers(r.Users, r.Chats)
		invite.Folder, err = s.inviteFolder(ctx, api, int64(r.FilterID), nil)
		if err != nil {
			return invite, err
		}
		missing, already = r.MissingPeers, r.AlreadyPeers
	default:
		return invite, model.ErrLinkNotFound
	}
	invite.Peers = s.invitePeers(missing, already)
	if invite.Folder.ID != 0 {
		s.updateOfferFromInvite(invite)
	}
	return invite, nil
}

func (s *Store) invitePeers(missing, already []tg.PeerClass) []model.FolderInvitePeer {
	var rows []model.FolderInvitePeer
	seen := make(map[int64]bool)
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	appendPeers := func(raw []tg.PeerClass, joined bool) {
		for _, peer := range raw {
			id := peerID(peer)
			if id == 0 || seen[id] {
				continue
			}
			seen[id] = true
			record := s.history.peers[id]
			rows = append(rows, model.FolderInvitePeer{
				Chat: record.withMetadata(model.Chat{ID: id}), Already: joined,
				Unavailable: !validInvitePeer(record),
				Member:      record.Rights.Known && !record.Rights.Left && (record.Kind == "channel" || record.Kind == "chat"),
			})
		}
	}
	appendPeers(missing, false)
	appendPeers(already, true)
	return rows
}

func validInvitePeer(p peerRecord) bool {
	switch p.Kind {
	case "chat":
		return p.Rights.Known
	case "channel", "user":
		return p.Rights.Known && (p.Hash != 0 || p.Rights.Self)
	default:
		return false
	}
}

func (s *Store) JoinFolderInvite(ctx context.Context, slug string, folderID int64, selected []int64) (int64, error) {
	if len(selected) == 0 {
		return 0, model.ErrFolderTypes
	}
	ctx, api, _, _, done, err := s.peerOperation(ctx, selected[0])
	if err != nil {
		return 0, err
	}
	defer done()
	peers := make([]tg.InputPeerClass, 0, len(selected))
	s.history.mu.Lock()
	for _, id := range selected {
		record := s.history.peers[id]
		if !validInvitePeer(record) {
			s.history.mu.Unlock()
			return 0, model.ErrChatInaccessible
		}
		peers = append(peers, record.input())
	}
	s.history.mu.Unlock()
	updates, err := api.ChatlistsJoinChatlistInvite(ctx, &tg.ChatlistsJoinChatlistInviteRequest{Slug: slug, Peers: peers})
	if err != nil {
		return 0, folderInviteError(err)
	}
	// Membership changed on Telegram. From here on, a refresh failure must
	// not invite the user to submit the same join again.
	if err := s.Handle(ctx, updates); err != nil {
		return 0, errors.Join(model.ErrFolderImportSync, err)
	}
	s.addMissingDialogs(selected)
	if folderID == 0 {
		folderID = importedFolderID(updates)
	}
	if folderID == 0 {
		// A generic filter-list update has no ID. The slug identifies the
		// imported folder even if another device added a namesake meanwhile.
		var invite model.FolderInvite
		invite, err = s.CheckFolderInvite(ctx, slug)
		folderID = invite.Folder.ID
	}
	if err == nil && folderID != 0 {
		_, err = s.inviteFolder(ctx, api, folderID, selected)
	}
	if err != nil || folderID == 0 {
		return 0, errors.Join(model.ErrFolderImportSync, err)
	}
	return folderID, nil
}

func importedFolderID(updates tg.UpdatesClass) int64 {
	var all []tg.UpdateClass
	switch u := updates.(type) {
	case *tg.Updates:
		all = u.Updates
	case *tg.UpdatesCombined:
		all = u.Updates
	case *tg.UpdateShort:
		all = []tg.UpdateClass{u.Update}
	}
	var id int64
	for _, update := range all {
		if u, ok := update.(*tg.UpdateDialogFilter); ok {
			if f, shared := u.Filter.(*tg.DialogFilterChatlist); shared {
				if id != 0 && id != int64(f.ID) {
					return 0
				}
				id = int64(f.ID)
			}
		}
	}
	return id
}

func (s *Store) addMissingDialogs(selected []int64) {
	known := make(map[int64]bool)
	for _, c := range s.FolderDialogs() {
		known[c.ID] = true
	}
	var added []int64
	for _, id := range selected {
		if !known[id] {
			added = append(added, id)
		}
	}
	if len(added) > 0 {
		s.addDialogs(added)
	}
}
