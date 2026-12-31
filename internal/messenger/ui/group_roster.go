// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func (p *chatInfo) groupDirectory() model.GroupDirectory {
	if p.own != nil || p.closed || p.chat.Kind != model.KindGroup || p.chat.DirectMessages {
		return nil
	}
	s, ok := p.source.(model.GroupDirectory)
	if !ok || !s.HasGroupRoster(p.chat.ID) {
		return nil
	}
	return s
}

// Open the member list as the first section over the profile. There is
// no management home or administrative draft underneath it.
func (p *chatInfo) openMembers() {
	s := p.groupDirectory()
	if s == nil {
		return
	}
	m := &managePage{info: p, id: p.chat.ID}
	p.manage = m
	list := m.newPeople(model.Subscribers, s)
	list.directory = s
	list.reload = func() {
		m.revision = s.ManageRevision(m.id)
		list.people = nil
		list.more = false
		manageJob(m, func(ctx context.Context) (model.GroupRoster, error) { return s.GroupRoster(ctx, m.id) }, func(r model.GroupRoster, err error, l localization.Catalog) {
			if err != nil {
				m.failed(err, l)
				return
			}
			m.original, m.draft = r.Group, r.Group
			list.self = r.Self
			if r.Group.CanList(model.Subscribers) {
				list.load(false, false)
			}
		})
	}
	list.reload()
}

// Even with a hidden participant list the account can have its own tag.
func (p *peoplePage) hiddenMembers(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	var own layout.Widget
	if p.self.Member {
		own = func(gtx layout.Context) layout.Dimensions { return p.rowPerson(gtx, l, p.self) }
	}
	return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return manageColumn(gtx, own, manageHint(p.m.text(l, "membersHidden")))
	})
}
