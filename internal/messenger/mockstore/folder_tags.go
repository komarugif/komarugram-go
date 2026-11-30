// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"komarugram/internal/messenger/model"
	"slices"
)

func (s *Store) FolderTagSnapshot() (bool, []model.Folder) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.folderTags, s.folders
}
func (s *Store) SetFolderTags(ctx context.Context, on bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	if !s.me.Premium {
		s.mu.Unlock()
		return model.ErrFolderTagsPremium
	}
	s.folderTags = on
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	return nil
}
func (s *Store) SetFolderColor(ctx context.Context, f model.Folder, color int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	i := slices.Index(model.FolderIDs(s.folders), f.ID)
	if !s.me.Premium || !s.folderTags || f.ID == 0 || i < 0 || color < -1 || color > 6 || !s.folders[i].SameRules(f) {
		s.mu.Unlock()
		return model.ErrFolderConflict
	}
	s.folders = slices.Clone(s.folders)
	s.folders[i].Color = nil
	if color >= 0 {
		s.folders[i].Color = &color
	}
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	return nil
}
