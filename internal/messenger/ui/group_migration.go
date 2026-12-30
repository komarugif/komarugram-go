// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// upgrade is a save step. In particular, changing a switch or entering a
// subpage is never permission to convert the group.
func (m *managePage) upgrade(resume func()) {
	s, ok := m.store.(model.GroupMigration)
	l := m.top().catalog
	if !ok || !m.original.CanEdit(model.ChannelMigrate) {
		m.toast(model.ErrChatInaccessible, l)
		return
	}
	id := m.id
	if to := s.MigratedGroup(id); to != 0 {
		m.adoptGroup(to, resume)
		return
	}
	m.ask(l.T("manage.basic"), m.text(l, "convert"), func() {
		manageJob(m, func(ctx context.Context) (int64, error) {
			return s.MigrateGroup(ctx, id)
		}, func(to int64, err error, l localization.Catalog) {
			if err != nil {
				m.toast(err, l)
				return
			}
			m.adoptGroup(to, resume)
		})
		m.top().writing = true
	})
}

// Replace the profile and all its readers, keeping the open editors.
// A failed read retries only the read, never the irreversible operation.
func (m *managePage) adoptGroup(to int64, resume func()) {
	p, v := m.info, m.top()
	chat := model.Chat{ID: to, Kind: model.KindGroup, Title: p.chat.Title}
	if store, ok := p.source.(model.Store); ok {
		if row, found := chatByID(store.Chats(), to); found {
			chat = row
		}
	}
	m.id = to
	m.awaitingGroup = true
	p.manage = nil
	p.Open(chat)
	p.manage = m
	reload := v.reload
	v.reload = func() {
		m.revision = m.store.ManageRevision(to)
		manageJob(m, func(ctx context.Context) (model.ChannelManage, error) {
			return m.store.ChannelManage(ctx, to)
		}, func(fresh model.ChannelManage, err error, l localization.Catalog) {
			if err == nil && fresh.Kind != model.Supergroup {
				err = model.ErrChatInaccessible
			}
			if err != nil {
				m.failed(err, l)
				return
			}
			v.reload = reload
			m.awaitingGroup = false
			m.rebaseGroup(fresh)
			if resume != nil {
				resume()
			}
		})
		v.writing = true
	}
	v.reload()
}

// The new peer owns the rights, counters and history setting. Carry over
// only explicit home edits, including those behind a permissions editor.
func (m *managePage) rebaseGroup(fresh model.ChannelManage) {
	before, want := m.original, m.draft
	m.original, m.draft = fresh, fresh
	if !m.ready {
		m.initFields()
		return
	}
	m.fillFields()
	if want.Title != before.Title {
		setManageField(m.title, want.Title)
	}
	if want.About != before.About {
		setManageField(m.about, want.About)
	}
	m.takeFields()
	if want.Username != before.Username {
		m.draft.Username, m.draft.Names = want.Username, want.Names
	}
	if want.JoinRequest != before.JoinRequest {
		m.draft.JoinRequest, m.draft.ApplyToInvites = want.JoinRequest, want.ApplyToInvites
	}
	if want.NoForwards != before.NoForwards {
		m.draft.NoForwards = want.NoForwards
	}
	if want.Forum != before.Forum {
		m.draft.Forum = want.Forum
	}
	if want.HiddenHistory != before.HiddenHistory {
		m.draft.HiddenHistory = want.HiddenHistory
	}
}

// A conversion can also arrive from another device. Open a separate history
// at its own position. No message id or reply target spans both chats.
func (a *App) followGroup() {
	s, ok := a.store.(model.GroupMigration)
	if !ok || a.selected == 0 {
		return
	}
	to := s.MigratedGroup(a.selected)
	if to == 0 {
		return
	}
	chat, ok := chatByID(a.folderDialogs(), to)
	if !ok {
		return
	}
	if a.history != nil && a.history.composer != nil {
		a.history.composer.moveGroupDraft(a.selected, chat)
	}
	a.open(chatPick{ID: to, Chat: &chat})
}
