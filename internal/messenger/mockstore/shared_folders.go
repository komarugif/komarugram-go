// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"komarugram/internal/messenger/model"
	"slices"
	"time"
)

func (s *Store) CheckFolderUpdates(ctx context.Context, f model.Folder) (model.FolderUpdates, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := model.FolderUpdates{CheckAfter: time.Hour}
	if f.Shared && !f.HasMyInvites && !s.dismissedFolder[f.ID] {
		for _, c := range s.chats {
			if (c.ID == 8 || c.ID == 13) && !f.Contains(c) {
				out.Peers = append(out.Peers, model.FolderInvitePeer{Chat: c, Member: true})
			}
		}
	}
	return out, ctx.Err()
}

func (s *Store) ApplyFolderUpdates(ctx context.Context, f model.Folder, ids []int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.Index(model.FolderIDs(s.folders), f.ID)
	if !f.Shared || i < 0 || !s.folders[i].SameRules(f) {
		return model.ErrFolderConflict
	}
	for _, id := range ids {
		if id != 8 && id != 13 || f.Contains(model.Chat{ID: id}) {
			return model.ErrFolderConflict
		}
	}
	if s.dismissedFolder == nil {
		s.dismissedFolder = map[int64]bool{}
	}
	s.dismissedFolder[f.ID] = true
	f.Included = slices.Concat(f.Included, ids)
	s.folders = slices.Clone(s.folders)
	s.folders[i] = f.WithDialogFlags(demoDialogFlags)
	return nil
}

func (s *Store) FolderLeaveChoices(ctx context.Context, f model.Folder) (model.FolderLeaveChoices, error) {
	var choices model.FolderLeaveChoices
	for _, c := range s.FolderDialogs() {
		if f.Contains(c) && (c.Kind == model.KindGroup || c.Kind == model.KindChannel) {
			choices.Peers = append(choices.Peers, model.FolderInvitePeer{Chat: c, Member: true})
			if !f.HasMyInvites && c.Kind == model.KindChannel {
				choices.Suggested = append(choices.Suggested, c.ID)
			}
		}
	}
	return choices, ctx.Err()
}

func (s *Store) LeaveSharedFolder(ctx context.Context, f model.Folder, ids []int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.Index(model.FolderIDs(s.folders), f.ID)
	if !f.Shared || i < 0 || !s.folders[i].SameRules(f) || s.folders[i].HasMyInvites != f.HasMyInvites {
		return model.ErrFolderConflict
	}
	for _, id := range ids {
		if !slices.ContainsFunc(s.chats, func(c model.Chat) bool {
			return c.ID == id && f.Contains(c) && (c.Kind == model.KindGroup || c.Kind == model.KindChannel)
		}) {
			return model.ErrFolderConflict
		}
	}
	s.chats = slices.DeleteFunc(slices.Clone(s.chats), func(c model.Chat) bool { return slices.Contains(ids, c.ID) })
	s.folders = slices.Delete(slices.Clone(s.folders), i, i+1)
	delete(s.folderLinks, f.ID)
	delete(s.dismissedFolder, f.ID)
	return nil
}
