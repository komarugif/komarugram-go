// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"fmt"
	"slices"

	"komarugram/internal/messenger/model"
)

func (s *Store) FolderLinks(ctx context.Context, f model.Folder) (model.FolderLinks, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := model.FolderLinks{Links: slices.Clone(s.folderLinks[f.ID])}
	for _, id := range slices.Concat(f.Pinned, f.Included) {
		for _, c := range s.chats {
			if c.ID == id {
				out.Peers = append(out.Peers, model.FolderLinkPeer{Chat: c, CanInvite: c.Kind == model.KindGroup || c.Kind == model.KindChannel})
				break
			}
		}
	}
	return out, ctx.Err()
}

func (s *Store) SaveFolderLink(ctx context.Context, f model.Folder, prev *model.FolderLink, next model.FolderLink) (model.FolderLink, error) {
	if err := ctx.Err(); err != nil {
		return model.FolderLink{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := slices.Index(model.FolderIDs(s.folders), f.ID)
	if idx < 0 || !f.SameRules(s.folders[idx]) || !f.Shareable() || len(next.Peers) == 0 {
		return model.FolderLink{}, model.ErrFolderConflict
	}
	links := slices.Clone(s.folderLinks[f.ID])
	next.Peers = slices.Clone(next.Peers)
	if prev != nil {
		at := slices.IndexFunc(links, func(l model.FolderLink) bool { return l.URL == prev.URL })
		if at < 0 {
			return model.FolderLink{}, model.ErrLinkNotFound
		}
		next.URL = prev.URL
		links[at] = next
	} else {
		s.linkNumber++
		next.URL = fmt.Sprintf("https://t.me/addlist/demo-%d", s.linkNumber)
		links = append(links, next)
	}
	if s.folderLinks == nil {
		s.folderLinks = map[int64][]model.FolderLink{}
	}
	s.folderLinks[f.ID] = links
	s.folders = slices.Clone(s.folders)
	s.folders[idx].Shared = true
	s.folders[idx].HasMyInvites = true
	return next, nil
}

func (s *Store) RevokeFolderLink(ctx context.Context, f model.Folder, url string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := slices.Index(model.FolderIDs(s.folders), f.ID)
	if idx < 0 {
		return model.ErrFolderConflict
	}
	links := slices.DeleteFunc(slices.Clone(s.folderLinks[f.ID]), func(l model.FolderLink) bool { return l.URL == url })
	s.folderLinks[f.ID] = links
	s.folders = slices.Clone(s.folders)
	s.folders[idx].HasMyInvites = len(links) > 0
	return nil
}
