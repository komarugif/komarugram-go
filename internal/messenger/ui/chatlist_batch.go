// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"slices"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func (list *chatList) reminder(c model.Chat) bool {
	marks, ok := list.menu.store.(model.DialogUnreadMarks)
	return ok && c.Unread == 0 && selectableChat(c) && marks.MarkedUnread(c.ID)
}

func (list *chatList) clearUnreadMark(id int64) {
	marks, ok := list.menu.store.(model.DialogUnreadMarks)
	if ok && marks.MarkedUnread(id) {
		list.selection.start(&list.menu, func(ctx context.Context, r *chatBatchResult) {
			r.err = marks.SetMarkedUnread(ctx, id, false)
		})
	}
}

// actions is in display order. Mixed selections read, mute and pin only
// the chats that still need the change. Unarchive only archived members.
func (s *chatSelection) actions(m *chatRowMenu) []chatRowAction {
	if len(s.picked) == 0 {
		return nil
	}
	out := make([]chatRowAction, 0, 12)
	if s.result == nil && !m.frozen.Frozen() {
		marks, _ := m.store.(model.DialogUnreadMarks)
		_, mute := m.store.(model.NotificationSetter)
		archive := m.archiveSave == nil && m.archiveStore != nil && m.archiveOn != nil && m.archiveOn()
		remove := m.remover != nil && m.remove != nil
		clearHistory, block := remove, m.blocker != nil && m.block != nil
		read, unmuted, archived, unpinned := false, false, false, false
		for _, c := range s.picked {
			read = read || c.Unread > 0 || c.UnreadMentions > 0 || marks != nil && marks.MarkedUnread(c.ID)
			mute = mute && c.Kind != model.KindSaved && !c.Forum
			unmuted = unmuted || !c.Muted
			archive = archive && c.Kind != model.KindSaved
			archived = archived || c.Archived
			unpinned = unpinned || !c.Pinned
			if remove || clearHistory {
				r := m.remover.Removals(c.ID)
				safe := len(s.picked) == 1 || c.Kind != model.KindSaved
				remove = remove && safe && (r.Delete || r.Leave)
				clearHistory = clearHistory && safe && r.Clear && (len(s.picked) == 1 || c.Kind != model.KindChannel && !c.Forum)
			}
			if block {
				r := m.blocker.BlockRights(c.ID)
				block = r.Can && !r.Blocked && !r.Contact
			}
		}
		if read && m.store != nil {
			out = append(out, chatRowRead)
		} else if marks != nil {
			out = append(out, chatRowUnread)
		}
		if mute {
			if unmuted {
				out = append(out, chatRowMute)
			} else {
				out = append(out, chatRowUnmute)
			}
		}
		if archive {
			if archived {
				out = append(out, chatRowUnarchive)
			} else {
				out = append(out, chatRowArchive)
			}
		}
		folders := m.folderStore != nil && m.folderSave == nil
		if s.section.folder != 0 && folders {
			if unpinned {
				out = append(out, chatRowFolderPin)
			} else {
				out = append(out, chatRowFolderUnpin)
			}
		} else if s.section.kind == sectionAll && m.store != nil {
			if unpinned {
				out = append(out, chatRowPin)
			} else {
				out = append(out, chatRowUnpin)
			}
		}
		if remove {
			out = append(out, chatRowDelete)
		}
		if folders {
			add, take := false, false
			for _, f := range m.folderStore.Folders() {
				if f.ID == 0 {
					continue
				}
				if s.section.kind == sectionArchive {
					f = f.ForArchive()
				}
				if f.ID == s.section.folder {
					take = true
				} else if !add {
					add = slices.ContainsFunc(s.picked, func(c model.Chat) bool { return !f.Contains(c) })
				}
			}
			if add {
				out = append(out, chatRowAddFolder)
			}
			if take {
				out = append(out, chatRowRemoveFolder)
			}
		}
		if clearHistory {
			out = append(out, chatRowClear)
		}
		if block {
			out = append(out, chatRowBlock)
		}
	}
	return append(out, chatRowSelectAll, chatRowDeselect)
}

func (s *chatSelection) perform(action chatRowAction, m *chatRowMenu, t *toast, l localization.Catalog) {
	if !slices.Contains(s.actions(m), action) {
		return
	}
	chats := s.picked
	switch action {
	case chatRowDeselect:
		s.clear()
	case chatRowSelectAll:
		s.selectAll()
	case chatRowDelete, chatRowClear, chatRowBlock:
		if len(chats) == 1 {
			if action == chatRowBlock {
				m.block(chats[0])
			} else {
				m.remove(chats[0], action == chatRowClear)
			}
			s.clear()
			return
		}
		s.confirm.open(chats, action, m)
	case chatRowAddFolder:
		m.section = s.section
		m.folderChoice.openSelection(chats, m.folderStore.Folders(), s.section.kind == sectionArchive)
	case chatRowFolderPin, chatRowFolderUnpin, chatRowRemoveFolder:
		change := model.FolderPinChat
		if action == chatRowFolderUnpin {
			change = model.FolderUnpinChat
		}
		if action == chatRowRemoveFolder {
			change = model.FolderRemoveChat
		}
		for _, f := range m.folderStore.Folders() {
			if f.ID == s.section.folder {
				s.changeFolder(m, f, change)
				return
			}
		}
	case chatRowRead:
		store := m.store
		marks, _ := store.(model.DialogUnreadMarks)
		var targets []model.FolderReadChat
		for _, c := range chats {
			marked := marks != nil && marks.MarkedUnread(c.ID)
			if c.Unread > 0 || c.UnreadMentions > 0 || marked {
				targets = append(targets, model.FolderReadChat{ID: c.ID, Top: c.Last.ID, Unread: c.Unread, Mentions: c.UnreadMentions, Forum: c.Forum, Marked: marked})
			}
		}
		s.start(m, func(ctx context.Context, result *chatBatchResult) {
			if reader, ok := store.(model.FolderActions); ok {
				result.err = reader.ReadFolderChats(ctx, targets)
				return
			}
			for _, target := range targets {
				store.MarkChatRead(target.ID)
			}
		})
	case chatRowUnread:
		store := m.store.(model.DialogUnreadMarks)
		s.each(m, func(ctx context.Context, c model.Chat) error { return store.SetMarkedUnread(ctx, c.ID, true) })
	case chatRowMute, chatRowUnmute:
		store := m.store.(model.NotificationSetter)
		mute := action == chatRowMute
		s.each(m, func(ctx context.Context, c model.Chat) error {
			if c.Muted == mute {
				return nil
			}
			return store.SetChatMuted(ctx, c.ID, mute)
		})
	case chatRowArchive, chatRowUnarchive:
		store, archive := m.archiveStore, action == chatRowArchive
		var ids []int64
		for _, c := range chats {
			if c.Archived != archive {
				ids = append(ids, c.ID)
			}
		}
		kept := m.keepPins(ids)
		s.start(m, func(ctx context.Context, result *chatBatchResult) {
			if archive && m.archived != nil {
				result.tell = func() { m.archived(kept) }
			}
			if batch, ok := store.(model.ChatArchiveBatch); ok {
				result.err = batch.SetChatsArchived(ctx, ids, archive)
				return
			}
			for _, id := range ids {
				if result.err = store.SetChatArchived(ctx, id, archive); result.err != nil {
					return
				}
			}
		})
	case chatRowPin, chatRowUnpin:
		pin := action == chatRowPin
		local, _ := m.store.(model.LocalPremiumSource)
		if pin && m.premium != nil && (local == nil || !local.LocalPinsEnabled()) {
			premium := m.premium.Premium()
			count := model.PinnedCount(s.rows)
			for _, c := range chats {
				if !c.Pinned {
					count++
				}
			}
			if limit := premium.Limit("dialogs_pinned_limit"); limit > 0 && count > limit {
				t.Show(pinLimitText(premium, limit, l))
				return
			}
		}
		store := m.store
		// Each newly pinned chat goes first. Walk backwards to preserve
		// their order in the list.
		var ids []int64
		for _, c := range chats {
			if c.Pinned != pin {
				ids = append(ids, c.ID)
			}
		}
		kept := m.keepPins(ids)
		s.start(m, func(ctx context.Context, result *chatBatchResult) {
			if !pin && m.unpinned != nil {
				result.tell = func() { m.unpinned(kept) }
			}
			for _, c := range slices.Backward(chats) {
				if c.Pinned == pin {
					continue
				}
				if err := store.PinChat(ctx, c.ID, pin); err != nil {
					result.err = err
					return
				}
			}
		})
	}
}

// A folder edit is a single versioned save, even for many selected rows.
func (s *chatSelection) changeFolder(m *chatRowMenu, base model.Folder, change model.FolderChatAction) {
	store, chats, archive := m.folderStore, s.picked, s.section.kind == sectionArchive
	s.start(m, func(ctx context.Context, result *chatBatchResult) {
		draft := base
		if archive {
			draft = draft.ForArchive()
		}
		for _, c := range slices.Backward(chats) {
			draft, result.err = draft.WithChat(c, change)
			if result.err != nil {
				result.problem = folderChangeError(result.err)
				return
			}
		}
		draft.ExcludeArchived = base.ExcludeArchived
		if result.err = store.SaveFolder(ctx, &base, draft); result.err != nil {
			result.problem = folderChangeError(result.err)
		}
	})
}

type chatBatchResult struct {
	err     error
	problem string
	// tell follows on the window's goroutine, where the change was made.
	tell func()
}

// Run writes in order and stop on the first failure, including a flood wait.
// The job owns the snapshot even if a different folder is opened meanwhile.
func (s *chatSelection) each(m *chatRowMenu, change func(context.Context, model.Chat) error) {
	chats := s.picked
	s.start(m, func(ctx context.Context, r *chatBatchResult) {
		for _, c := range chats {
			if r.err = change(ctx, c); r.err != nil {
				return
			}
		}
	})
}

func (s *chatSelection) start(m *chatRowMenu, work func(context.Context, *chatBatchResult)) {
	if s.result != nil || m.frozen.Frozen() {
		return
	}
	ch := make(chan chatBatchResult, 1)
	s.result = ch
	var result chatBatchResult
	invalidate := m.invalidate
	s.clear()
	go func() {
		if invalidate != nil {
			defer invalidate()
		}
		defer crash.Recover("selected chats", func(e *crash.Panic) { result.err = e; ch <- result })
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		work(ctx, &result)
		ch <- result
	}()
}

func (s *chatSelection) drain(t *toast, l localization.Catalog) {
	select {
	case r := <-s.result:
		s.result = nil
		switch {
		case r.problem != "":
			t.Show(l.T(r.problem))
		case errors.Is(r.err, model.ErrPinnedTooMuch):
			t.Show(l.T("chat_row.pin_failed"))
		case r.err != nil:
			t.Show(l.Format("chat_selection.failed", map[string]string{"error": mediaErrorText(r.err)}))
		case r.tell != nil:
			r.tell()
		}
	default:
	}
}
