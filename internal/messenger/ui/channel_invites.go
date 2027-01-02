// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"strconv"
	"strings"
	"time"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

type invitePage struct {
	*manageSection
	m               *managePage
	store           model.ChannelInvites
	owner           int64
	active, revoked model.InviteList
	controls        map[string]*personButtons
}

func (m *managePage) invites(owner int64) *invitePage {
	v := m.push("links")
	p := &invitePage{manageSection: v, m: m, store: m.store.(model.ChannelInvites), owner: owner, controls: map[string]*personButtons{}}
	v.reload = func() {
		type lists struct{ active, revoked model.InviteList }
		manageJob(m, func(ctx context.Context) (out lists, err error) {
			out.active, err = p.store.Invites(ctx, m.id, owner, false, model.ChannelInvite{})
			if err == nil {
				out.revoked, err = p.store.Invites(ctx, m.id, owner, true, model.ChannelInvite{})
			}
			return
		}, func(data lists, err error, l localization.Catalog) {
			if err != nil {
				m.failed(err, l)
				return
			}
			p.active, p.revoked = data.active, data.revoked
		})
	}
	v.body = p.layout
	v.reload()
	return p
}

func (p *invitePage) more(list *model.InviteList) {
	last := list.Links[len(list.Links)-1]
	revoked := list == &p.revoked
	manageJob(p.m, func(ctx context.Context) (model.InviteList, error) {
		return p.store.Invites(ctx, p.m.id, p.owner, revoked, last)
	}, func(page model.InviteList, err error, l localization.Catalog) {
		if err != nil {
			p.m.toast(err, l)
			return
		}
		list.Links = append(list.Links, page.Links...)
		list.More = page.More
	})
}

func (p *invitePage) write(action model.InviteEdit, b model.ChannelInvite) {
	m := p.m
	var out model.ChannelInvite
	manageWrite(m, func(ctx context.Context) (err error) {
		out, err = p.store.EditInvite(ctx, m.id, action, b)
		return err
	}, func(err error, l localization.Catalog) {
		if err != nil {
			m.toast(err, l)
			return
		}
		if p.owner == 0 {
			switch action {
			case model.CreateInvite:
				m.draft.Links++
			case model.RevokeInvite:
				if b.Permanent {
					m.draft.Permanent = out.URL
					m.original.Permanent = out.URL
				} else {
					m.draft.Links = max(0, m.draft.Links-1)
				}
			}
			m.original.Links = m.draft.Links
		}
		for m.top() != p.manageSection {
			m.back()
		}
		p.reload()
	})
}

func (p *invitePage) confirm(k model.InviteEdit, b model.ChannelInvite, l localization.Catalog) {
	ask, action := "revokeAsk", "revoke"
	if b.Permanent {
		ask, action = "replaceAsk", "replace"
	}
	if k == model.DeleteInvite {
		ask, action = "deleteAsk", "deleteLink"
	}
	if k == model.ClearInvites {
		ask, action = "clearAsk", "clearLinks"
	}
	p.m.ask(l.T("manage."+ask), l.T("manage."+action), func() { p.write(k, b) })
}

func (p *invitePage) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	m, v := p.m, p.manageSection
	var first, links, owners, old []layout.Widget
	if p.owner == 0 {
		links = append(links, v.row("new", iconAddNews, l.T("manage.createLink"), "", func() { p.form(model.ChannelInvite{}) }))
		for _, a := range m.draft.Owners {
			owners = append(owners, v.row("admin"+strconv.FormatInt(a.Chat.ID, 10), iconAdmins, a.Chat.Title, settingrules.GroupDigits(a.Count), func() { m.invites(a.Chat.ID) }))
		}
	}
	for _, b := range p.active.Links {
		if b.Permanent {
			first = append(first, p.link(b, l))
			continue
		}
		links = append(links, p.link(b, l))
	}
	if p.active.More {
		links = append(links, v.row("more", iconLink, l.T("manage.loadMore"), "", func() { p.more(&p.active) }))
	}
	if len(p.revoked.Links) > 0 {
		old = append(old, manageHint(l.T("manage.revoked")))
		for _, b := range p.revoked.Links {
			old = append(old, p.link(b, l))
		}
		if p.revoked.More {
			old = append(old, v.row("older", iconLink, l.T("manage.loadMore"), "", func() { p.more(&p.revoked) }))
		}
		old = append(old, v.row("clear", iconDelete, l.T("manage.clearLinks"), "", func() { p.confirm(model.ClearInvites, model.ChannelInvite{Admin: p.owner}, l) }))
	}
	if len(first)+len(links)+len(old) == 0 {
		links = append(links, manageHint(l.T("manage.empty")))
	}
	return manageColumn(gtx, v.card(0, first...), v.card(1, links...), v.card(2, owners...), v.card(3, old...))
}

func (m *managePage) inviteDetail(b model.ChannelInvite, l localization.Catalog) string {
	count := func(key string, n int) string {
		return l.Format("manage."+key, map[string]string{"count": settingrules.GroupDigits(n)})
	}
	parts := []string{count("used", b.Used)}
	if b.Limit > 0 {
		parts = append(parts, count("left", max(0, b.Limit-b.Used)))
	}
	if b.Expires != 0 {
		when := time.Unix(int64(b.Expires), 0)
		if when.Before(time.Now()) {
			parts = append(parts, l.T("manage.expired"))
		} else {
			parts = append(parts, when.Format("02.01.2006 15:04"))
		}
	}
	if b.Requested > 0 {
		parts = append(parts, m.text(l, "requests")+" · "+settingrules.GroupDigits(b.Requested))
	} else if b.Approval {
		parts = append(parts, l.T("manage.approval"))
	}
	return strings.Join(parts, "  ·  ")
}

func inviteTone(gtx layout.Context, b model.ChannelInvite) token.MatColor {
	sc := scheme(gtx)
	now := int(time.Now().Unix())
	switch {
	case b.Revoked:
		return sc.Outline
	case b.Limit > 0 && b.Used >= b.Limit || b.Expires > 0 && now >= b.Expires:
		return sc.Error.Color
	case b.Price > 0:
		return sc.Tertiary.Color
	case b.Limit > 0 && 4*b.Used >= 3*b.Limit || b.Expires > b.Date && 4*(now-b.Date) >= 3*(b.Expires-b.Date):
		return sc.ErrorContainer.OnColor
	case b.Limit > 0 || b.Expires > 0:
		return sc.Secondary.Color
	}
	return sc.Primary.Color
}

func (p *invitePage) link(b model.ChannelInvite, l localization.Catalog) layout.Widget {
	it := p.item(b.URL)
	c := p.controls[b.URL]
	if c == nil {
		c = new(personButtons)
		p.controls[b.URL] = c
	}
	return func(gtx layout.Context) layout.Dimensions {
		title := b.Title
		if b.Permanent && !b.Revoked {
			title = l.T("manage.permanent")
		}
		if title == "" {
			title = strings.TrimPrefix(b.URL, "https://t.me/")
		}
		it.trailingPx = gtx.Dp(40)
		it.trailing = func(gtx layout.Context) layout.Dimensions {
			return navigationButtonColor(gtx, &c.more, iconMore, l.T("manage.menu"), scheme(gtx).SurfaceVariant.OnColor)
		}
		if it.click.Clicked(gtx) {
			if b.Revoked {
				p.actions(b, l)
			} else {
				p.detail(b)
			}
		}
		// Asked for before the button is drawn, which takes its clicks.
		asked := c.more.Clicked(gtx)
		dims := it.layoutWith(gtx, func(gtx layout.Context) layout.Dimensions {
			return iconLink(gtx, inviteTone(gtx, b))
		}, gtx.Dp(24), title, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, p.m.inviteDetail(b, l), token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 2)
		})
		if c.context(gtx, dims.Size) || asked {
			p.actions(b, l)
		}
		return dims
	}
}

func (p *invitePage) actions(b model.ChannelInvite, l localization.Catalog) {
	m := p.m
	if b.Revoked {
		m.menu.show(manageAction{iconDelete, l.T("manage.deleteLink"), func() { p.confirm(model.DeleteInvite, b, l) }})
		return
	}
	items := []manageAction{
		{iconCopy, l.T("info.copy_link"), func() { m.pendingCopy = b.URL }},
		{iconForward, l.T("rich.share"), func() { m.pendingShare = b.URL }},
		{iconQRCode, l.T("info.qr"), func() { m.info.qr.address = b.URL; m.info.OpenQR() }},
	}
	key := "replace"
	if !b.Permanent {
		key = "revoke"
		items = append(items, manageAction{iconEdit, l.T("manage.editLink"), func() { p.form(b) }})
	}
	m.menu.show(append(items, manageAction{iconDelete, l.T("manage." + key), func() { p.confirm(model.RevokeInvite, b, l) }})...)
}

func (p *invitePage) detail(b model.ChannelInvite) {
	m := p.m
	v := m.push("linkPage")
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		link := m.linkRows(gtx, l, b.URL)
		link = append(link, manageHint(l.T("manage.created")+" "+b.By+" · "+time.Unix(int64(b.Date), 0).Format("02.01.2006 15:04")), manageHint(p.m.inviteDetail(b, l)))
		if b.Price > 0 {
			link = append(link, func(gtx layout.Context) layout.Dimensions { return giftPrice(gtx, int64(b.Price)) })
		}
		people := []layout.Widget{v.row("joined", iconGroups, m.text(l, "joined"), settingrules.GroupDigits(b.Used), func() { m.importers(&b, false) })}
		if b.Requested > 0 {
			people = append(people, v.row("requested", iconRequests, m.text(l, "requests"), settingrules.GroupDigits(b.Requested), func() { m.importers(&b, true) }))
		}
		var actions []layout.Widget
		key := "replace"
		if !b.Permanent {
			key = "revoke"
			actions = append(actions, v.row("edit", iconEdit, l.T("manage.editLink"), "", func() { p.form(b) }))
		}
		actions = append(actions, v.row("revoke", iconDelete, l.T("manage."+key), "", func() { p.confirm(model.RevokeInvite, b, l) }))
		return manageColumn(gtx, v.card(0, link...), v.card(1, people...), v.card(2, actions...))
	}
}

func (m *managePage) importers(link *model.ChannelInvite, requested bool) {
	key := "joined"
	if requested {
		key = "requests"
	}
	v := m.push(key)
	s := m.store.(model.ChannelInvites)
	var search widget.Editor
	var clear searchClear
	search.SingleLine = true
	var people []model.ChannelPerson
	var query, url string
	if link != nil {
		url = link.URL
	}
	controls := map[int64]*personButtons{}
	var more bool
	load := func(appendPage bool) {
		last := model.ChannelPerson{}
		if appendPage {
			last = people[len(people)-1]
		} else {
			people = nil
			more = false
		}
		q := query
		manageJob(m, func(ctx context.Context) (model.PeoplePage, error) {
			return s.Importers(ctx, m.id, url, requested, q, last)
		}, func(page model.PeoplePage, err error, l localization.Catalog) {
			if err != nil {
				m.failed(err, l)
				return
			}
			people = append(people, page.People...)
			more = page.More
		})
	}
	v.reload = func() { load(false) }
	v.update = func(gtx layout.Context, l localization.Catalog) {
		for {
			if _, ok := search.Update(gtx); !ok {
				break
			}
		}
		if q := strings.TrimSpace(search.Text()); q != query {
			query = q
			load(false)
			v.soft = true
		}
	}
	decide := func(person model.ChannelPerson, approve bool) {
		manageWrite(m, func(ctx context.Context) error {
			return s.JoinRequest(ctx, m.id, person.Chat.ID, approve)
		}, func(err error, l localization.Catalog) {
			if err != nil {
				m.toast(err, l)
				return
			}
			m.draft.Requests = max(0, m.draft.Requests-1)
			m.original.Requests = m.draft.Requests
			if approve {
				m.draft.Members++
				m.original.Members = m.draft.Members
			}
			if link != nil {
				link.Requested = max(0, link.Requested-1)
				if approve {
					link.Used++
				}
			}
			if m.draft.Requests == 0 {
				m.back()
				return
			}
			load(false)
		})
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		var rows []layout.Widget
		if requested && link == nil {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				return manageSearch(gtx, &search, &clear, l)
			})
		}
		for _, a := range people {
			b := controls[a.Chat.ID]
			if b == nil {
				b = new(personButtons)
				controls[a.Chat.ID] = b
			}
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				if b.open.Clicked(gtx) {
					m.profile(a.Chat)
				}
				if b.accept.Clicked(gtx) {
					decide(a, true)
				} else if b.reject.Clicked(gtx) {
					decide(a, false)
				}
				return personRow(gtx, l, a.Chat, a.By, m.info.drawAvatar, &b.open, func(gtx layout.Context) layout.Dimensions {
					if !requested {
						return layout.Dimensions{}
					}
					if gtx.Constraints.Max.X < gtx.Dp(410) {
						return layout.Flex{}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return navigationButtonColor(gtx, &b.accept, iconCheck, l.T("manage.approveUser"), scheme(gtx).Primary.Color)
						}), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return navigationButtonColor(gtx, &b.reject, iconClose, l.T("manage.reject"), scheme(gtx).Error.Color)
						}))
					}
					yes := func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &b.accept, l.T("manage.approveUser"))
					}
					no := func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &b.reject, l.T("manage.reject")) }
					return layout.Flex{}.Layout(gtx, layout.Rigid(yes), layout.Rigid(no))
				})
			})
		}
		if len(people) == 0 {
			rows = append(rows, manageHint(l.T("manage.empty")))
		}
		if more {
			rows = append(rows, v.row("more", iconGroups, l.T("manage.loadMore"), "", func() { load(true) }))
		}
		return manageColumn(gtx, v.card(0, rows...))
	}
	v.reload()
}
