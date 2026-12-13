// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"slices"

	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

func (s *Store) FolderTagSnapshot() (bool, []model.Folder) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.filterSelf == 0 {
		return false, nil
	}
	return s.filters.TagsEnabled, s.folders
}

func (s *Store) SetFolderTags(ctx context.Context, enabled bool) error {
	if !s.Premium().Active {
		return model.ErrFolderTagsPremium
	}
	ctx, _, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return err
	}
	defer done()
	s.filterLoad.Lock()
	defer s.filterLoad.Unlock()
	api, self, current, err := s.filtersForEdit(ctx)
	if err != nil {
		return err
	}
	if current.TagsEnabled == enabled {
		return nil
	}
	ok, err := api.MessagesToggleDialogFilterTags(ctx, enabled)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("folder tag setting refused")
	}
	current.SetTagsEnabled(enabled)
	return s.keepFolderChange(ctx, self, current)
}

func (s *Store) SetFolderColor(ctx context.Context, folder model.Folder, color int) error {
	if !s.Premium().Active {
		return model.ErrFolderTagsPremium
	}
	if folder.ID == 0 || color < model.FolderColorNone || color > 6 {
		return model.ErrFolderConflict
	}
	ctx, _, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return err
	}
	defer done()
	s.filterLoad.Lock()
	defer s.filterLoad.Unlock()
	api, self, current, err := s.filtersForEdit(ctx)
	if err != nil {
		return err
	}
	if !current.TagsEnabled {
		return model.ErrFolderConflict
	}
	index := slices.IndexFunc(current.Filters, func(raw tg.DialogFilterClass) bool {
		f, ok := raw.(interface{ GetID() int })
		return ok && int64(f.GetID()) == folder.ID
	})
	if index < 0 {
		return model.ErrFolderConflict
	}
	live, _ := dialogFolder(self, current.Filters[index], nil)
	if !live.SameRules(folder) {
		return model.ErrFolderConflict
	}
	if live.TagColor() == color {
		return nil
	}
	if live.TagColor() != folder.TagColor() {
		return model.ErrFolderConflict
	}
	var raw tg.DialogFilterClass
	switch f := current.Filters[index].(type) {
	case *tg.DialogFilter:
		copy := *f
		copy.SetColor(color)
		if color < 0 {
			copy.Flags.Unset(27)
			copy.Color = 0
		}
		raw = &copy
	case *tg.DialogFilterChatlist:
		copy := *f
		copy.SetColor(color)
		if color < 0 {
			copy.Flags.Unset(27)
			copy.Color = 0
		}
		raw = &copy
	default:
		return model.ErrFolderConflict
	}
	ok, err := api.MessagesUpdateDialogFilter(ctx, &tg.MessagesUpdateDialogFilterRequest{ID: int(folder.ID), Filter: raw})
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("folder color refused")
	}
	current.Filters = slices.Clone(current.Filters)
	current.Filters[index] = raw
	return s.keepFolderChange(ctx, self, current)
}
