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

func exportLinkError(err error) error {
	if tgerr.Is(err, "INVITES_TOO_MUCH") {
		return model.ErrFolderLinkLimit
	}
	if tgerr.Is(err, "CHAT_ADMIN_REQUIRED", "CHANNEL_PRIVATE") {
		return model.ErrChatInaccessible
	}
	return folderInviteError(err)
}

func exportedLink(raw tg.ExportedChatlistInvite) model.FolderLink {
	link := model.FolderLink{Title: raw.Title, URL: raw.URL}
	for _, p := range raw.Peers {
		link.Peers = append(link.Peers, peerID(p))
	}
	return link
}

func linkFilter(f model.Folder) tg.InputChatlistDialogFilter {
	return tg.InputChatlistDialogFilter{FilterID: int(f.ID)}
}

func folderLinkSlug(url string) (string, error) {
	l, ok := model.ParseTelegramLink(url)
	if !ok || l.Kind != model.LinkFolderInvite {
		return "", model.ErrLinkNotFound
	}
	return l.Hash, nil
}

// Use the filter's own access hashes, including dialogs outside the loaded list.
func linkFilterPeers(filters []tg.DialogFilterClass, folder model.Folder) (int, []tg.InputPeerClass, error) {
	for i, raw := range filters {
		f, ok := raw.(interface{ GetID() int })
		if !ok || int64(f.GetID()) != folder.ID {
			continue
		}
		switch filter := raw.(type) {
		case *tg.DialogFilter:
			return i, slices.Concat(filter.PinnedPeers, filter.IncludePeers), nil
		case *tg.DialogFilterChatlist:
			return i, slices.Concat(filter.PinnedPeers, filter.IncludePeers), nil
		}
	}
	return -1, nil, model.ErrFolderConflict
}

// A settings window may close while Telegram is answering. Finish the
// request before closing the account cache and cancel it on disconnect.
func (s *Store) folderLinkSession(ctx context.Context) (context.Context, *tg.Client, func(), error) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing || c.api == nil {
		return nil, nil, nil, errNotConnected
	}
	c.wg.Add(1)
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(c.ctx, cancel)
	return child, c.api, func() { stop(); cancel(); c.wg.Done() }, nil
}

func (s *Store) FolderLinks(ctx context.Context, f model.Folder) (model.FolderLinks, error) {
	var out model.FolderLinks
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return out, err
	}
	defer done()
	s.mu.RLock()
	_, inputs, err := linkFilterPeers(s.filters.Filters, f)
	self := s.filterSelf
	s.mu.RUnlock()
	if err != nil {
		return out, err
	}
	if f.Shared {
		list, err := api.ChatlistsGetExportedInvites(ctx, linkFilter(f))
		if err != nil {
			return out, err
		}
		s.rememberPeers(list.Users, list.Chats)
		out.Links = make([]model.FolderLink, 0, len(list.Invites))
		for _, link := range list.Invites {
			out.Links = append(out.Links, exportedLink(link))
		}
	}
	// Fetch current invite rights, even when the account restored an old cache.
	allowed := map[int64]bool{}
	remember := func(chats []tg.ChatClass) {
		s.rememberPeers(nil, chats)
		for _, raw := range chats {
			switch c := raw.(type) {
			case *tg.Chat:
				allowed[peerID(&tg.PeerChat{ChatID: c.ID})] = !c.Deactivated && !c.Left && (c.Creator || c.AdminRights.InviteUsers)
			case *tg.Channel:
				allowed[peerID(&tg.PeerChannel{ChannelID: c.ID})] = !c.Left && !c.Monoforum && (c.Creator || c.AdminRights.InviteUsers || channelUsername(c) != "" && !c.JoinRequest)
			}
		}
	}
	if err = fetchFolderChats(ctx, api, inputs, remember); err != nil {
		return out, err
	}
	seen := map[int64]bool{}
	add := func(id int64) {
		if id == 0 || seen[id] {
			return
		}
		seen[id] = true
		out.Peers = append(out.Peers, model.FolderLinkPeer{Chat: s.chatFor(id, nil), CanInvite: allowed[id]})
	}
	for _, p := range inputs {
		add(inputPeerID(p, self))
	}
	for _, link := range out.Links {
		for _, id := range link.Peers {
			add(id)
		}
	}
	return out, nil
}

func fetchFolderChats(ctx context.Context, api *tg.Client, inputs []tg.InputPeerClass, remember func([]tg.ChatClass)) error {
	var groups []int64
	var channels []tg.InputChannelClass
	for _, p := range inputs {
		switch p := p.(type) {
		case *tg.InputPeerChat:
			groups = append(groups, p.ChatID)
		case *tg.InputPeerChannel:
			channels = append(channels, &tg.InputChannel{ChannelID: p.ChannelID, AccessHash: p.AccessHash})
		}
	}
	if err := fetchLinkPeers(groups, func(ids []int64) (tg.MessagesChatsClass, error) { return api.MessagesGetChats(ctx, ids) }, remember); err != nil {
		return err
	}
	if err := fetchLinkPeers(channels, func(ids []tg.InputChannelClass) (tg.MessagesChatsClass, error) {
		return api.ChannelsGetChannels(ctx, ids)
	}, remember); err != nil {
		return err
	}
	return nil
}

// An inaccessible peer can reject a whole batch. Isolate it so the other
// chats in the same folder are still available for export.
func fetchLinkPeers[T any](ids []T, fetch func([]T) (tg.MessagesChatsClass, error), remember func([]tg.ChatClass)) error {
	for chunk := range slices.Chunk(ids, 100) {
		res, err := fetch(chunk)
		if err == nil {
			remember(res.GetChats())
			continue
		}
		if !tgerr.Is(err, "CHANNEL_PRIVATE", "CHANNEL_INVALID", "CHAT_ID_INVALID") {
			return err
		}
		if len(chunk) > 1 {
			mid := len(chunk) / 2
			if err = fetchLinkPeers(chunk[:mid], fetch, remember); err != nil {
				return err
			}
			if err = fetchLinkPeers(chunk[mid:], fetch, remember); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) SaveFolderLink(ctx context.Context, f model.Folder, previous *model.FolderLink, link model.FolderLink) (model.FolderLink, error) {
	var empty model.FolderLink
	if !f.Shareable() || len(link.Peers) == 0 {
		return empty, model.ErrFolderTypes
	}
	ctx, _, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return empty, err
	}
	defer done()
	s.filterLoad.Lock()
	defer s.filterLoad.Unlock()
	api, self, filters, err := s.filtersForEdit(ctx)
	if err != nil {
		return empty, err
	}
	i, known, err := linkFilterPeers(filters.Filters, f)
	if err != nil {
		return empty, err
	}
	current, _ := dialogFolder(self, filters.Filters[i], nil)
	if !f.SameRules(current) {
		return empty, model.ErrFolderConflict
	}
	var peers []tg.InputPeerClass
	if previous == nil || !slices.Equal(previous.Peers, link.Peers) {
		byID := map[int64]tg.InputPeerClass{}
		for _, p := range known {
			byID[inputPeerID(p, self)] = p
		}
		for _, id := range link.Peers {
			p := byID[id]
			if p == nil && previous != nil && slices.Contains(previous.Peers, id) {
				s.history.mu.Lock()
				record := s.history.peers[id]
				s.history.mu.Unlock()
				if validInvitePeer(record) {
					p = record.input()
				}
			}
			if p == nil {
				return empty, model.ErrChatInaccessible
			}
			peers = append(peers, p)
		}
	}
	if previous != nil {
		slug, err := folderLinkSlug(previous.URL)
		if err != nil {
			return empty, err
		}
		req := &tg.ChatlistsEditExportedInviteRequest{Chatlist: linkFilter(f), Slug: slug}
		if link.Title != previous.Title {
			req.SetTitle(link.Title)
		}
		if peers != nil {
			req.SetPeers(peers)
		}
		if peers == nil && link.Title == previous.Title {
			return *previous, nil
		}
		res, err := api.ChatlistsEditExportedInvite(ctx, req)
		if err != nil {
			return empty, exportLinkError(err)
		}
		return exportedLink(*res), nil
	}
	res, err := api.ChatlistsExportChatlistInvite(ctx, &tg.ChatlistsExportChatlistInviteRequest{Chatlist: linkFilter(f), Title: link.Title, Peers: peers})
	if err != nil {
		return empty, exportLinkError(err)
	}
	filters.Filters = slices.Clone(filters.Filters)
	filters.Filters[i] = res.Filter
	return exportedLink(res.Invite), s.keepFolderChange(ctx, self, filters)
}

func (s *Store) RevokeFolderLink(ctx context.Context, f model.Folder, url string) error {
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return err
	}
	defer done()
	slug, err := folderLinkSlug(url)
	if err != nil {
		return err
	}
	ok, err := api.ChatlistsDeleteExportedInvite(ctx, &tg.ChatlistsDeleteExportedInviteRequest{Chatlist: linkFilter(f), Slug: slug})
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("Telegram refused to revoke the folder link")
	}
	if err = s.loadDialogFilters(ctx, api, s.Me().ID); err != nil {
		return errors.Join(model.ErrFolderCache, err)
	}
	return nil
}
