// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"strconv"
	"strings"

	"gio-mw/widget/radio"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

func (m *managePage) communitySettings(s model.CommunityManager, d model.Community, deleted func()) {
	v := m.push("community.manage")
	f := communityForm{name: manageField(d.Title, 128)}
	choice := radio.NewRadios([]bool{false, true}, d.OnlyAdmins, func(bool) {})
	if d.Can(model.AdminInfo) {
		v.update = func(gtx layout.Context, l localization.Catalog) { f.name.Submitted(gtx) }
		v.valid = func() bool {
			title := strings.TrimSpace(f.name.Text())
			return title != "" && (title != d.Title || choice.GetValue() != d.OnlyAdmins || f.photo.path != "")
		}
		v.apply = func() {
			title, admins, photo := strings.TrimSpace(f.name.Text()), choice.GetValue(), f.photo.path
			manageWrite(m, func(ctx context.Context) error {
				if title != d.Title || admins != d.OnlyAdmins {
					if err := s.SaveCommunity(ctx, d.ID, title, admins); err != nil {
						return err
					}
				}
				if photo != "" {
					return s.(model.ProfilePhotoSetter).SetProfilePhoto(ctx, d.ID, photo, nil)
				}
				return nil
			}, func(err error, l localization.Catalog) {
				if err != nil {
					m.toast(err, l)
					return
				}
				m.back()
			})
		}
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		c := s.Community(d.ID)
		var fields, remove layout.Widget
		if c.Can(model.AdminInfo) {
			fields = f.fields(m, v, l)
		}
		policy := v.card(1, func(gtx layout.Context) layout.Dimensions { return layoutHeading(gtx, l.T("community.policy")) }, func(gtx layout.Context) layout.Dimensions {
			if !c.Can(model.AdminInfo) {
				gtx = gtx.Disabled()
			}
			choice.Update(gtx)
			return choice.LayoutWithDescriptions(gtx, radio.LeadingKind, map[bool]string{false: l.T("community.all"), true: l.T("community.onlyAdmins")}, map[bool]string{false: l.T("community.allHint"), true: l.T("community.onlyAdminsHint")})
		})
		rows := []layout.Widget{v.row("admins", iconAdmins, l.T("manage.admins"), settingrules.GroupDigits(c.Admins), func() { m.communityPeople(s, c, model.Administrators) })}
		if c.Can(model.AdminLinked) && c.Requests > 0 {
			rows = append(rows, v.row("requests", iconMessages, l.T("community.requests"), settingrules.GroupDigits(c.Requests), func() { m.communityRequests(s, c) }))
		}
		if c.Can(model.AdminBlock) {
			rows = append(rows, v.row("removed", iconBlock, l.T("community.removedUsers"), settingrules.GroupDigits(c.Kicked), func() { m.communityPeople(s, c, model.Blacklist) }))
		}
		var chats []layout.Widget
		if c.Can(model.AdminLinked) {
			v.item("addChat").wrapTitle = true
			chats = append(chats, v.row("addChat", iconAddNews, l.T("community.addChat"), "", func() { m.communityCandidates(s, c) }))
			for _, peer := range c.Peers {
				sub := l.T("community.visible")
				if peer.Hidden {
					sub = l.T("community.hidden")
				}
				chats = append(chats, v.row(strconv.FormatInt(peer.Chat.ID, 10), iconBlock, peer.Chat.Title, sub, func() { m.unlinkCommunity(s, c.ID, peer.Chat, l) }))
			}
		}
		if c.Creator {
			remove = v.card(4, v.row("delete", iconDelete, l.T("community.delete"), "", func() {
				m.ask(l.T("community.deleteAsk"), l.T("community.delete"), func() {
					manageWrite(m, func(ctx context.Context) error { return s.DeleteCommunity(ctx, c.ID) }, func(err error, l localization.Catalog) {
						if err != nil {
							m.toast(err, l)
							return
						}
						m.info.Close()
						deleted()
					})
				})
			}))
		}
		return manageColumn(gtx, fields, policy, v.card(2, rows...), v.card(3, chats...), remove)
	}
}

func (m *managePage) communityRequests(s model.CommunityManager, c model.Community) {
	v := m.push("community.requests")
	var page model.CommunityRequests
	load := func(offset string) {
		manageJob(m, func(ctx context.Context) (model.CommunityRequests, error) {
			return s.CommunityRequests(ctx, c.ID, offset)
		}, func(next model.CommunityRequests, err error, l localization.Catalog) {
			if err != nil {
				m.failed(err, l)
				return
			}
			if offset != "" {
				next.Requests = append(page.Requests, next.Requests...)
			}
			page = next
		})
	}
	v.reload = func() { load("") }
	v.reload()
	decide := func(chat int64, reject bool) {
		manageWrite(m, func(ctx context.Context) error { return s.DecideCommunityRequest(ctx, c.ID, chat, reject) }, func(err error, l localization.Catalog) {
			if err != nil {
				m.toast(err, l)
				return
			}
			v.reload()
		})
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		var actions, rows []layout.Widget
		if page.Total > 1 {
			for _, reject := range []bool{false, true} {
				key, icon := "acceptAll", iconDone
				if reject {
					key, icon = "declineAll", iconBlock
				}
				title := l.T("community." + key)
				actions = append(actions, v.row(key, icon, title, "", func() {
					m.ask(l.Format("community."+key+"Ask", map[string]string{"count": settingrules.GroupDigits(page.Total)}), title, func() { decide(0, reject) })
				}))
			}
		}
		for _, req := range page.Requests {
			id := strconv.FormatInt(req.Chat.ID, 10)
			sub := l.T("community.visible")
			if req.Hidden {
				sub = l.T("community.hidden")
			}
			rows = append(rows, func(gtx layout.Context) layout.Dimensions { return layoutHeading(gtx, req.Chat.Title) }, manageHint(req.By+" · "+sub),
				v.row("yes"+id, iconDone, l.T("community.accept"), "", func() { decide(req.Chat.ID, false) }),
				v.row("no"+id, iconBlock, l.T("community.decline"), "", func() { decide(req.Chat.ID, true) }))
		}
		if page.Next != "" {
			rows = append(rows, v.row("more", iconAddNews, l.T("manage.loadMore"), "", func() { load(page.Next) }))
		}
		if len(rows) == 0 {
			rows = append(rows, manageHint(l.T("community.noRequests")))
		}
		return manageColumn(gtx, v.card(0, actions...), v.card(1, rows...))
	}
}

func (m *managePage) communityPeople(s model.CommunityManager, c model.Community, kind model.PeopleKind) {
	key := map[model.PeopleKind]string{model.Administrators: "admins", model.Promote: "promote", model.Blacklist: "community.removedUsers", model.RestrictionPicker: "community.ban"}[kind]
	v := m.push(key)
	var page model.PeoplePage
	var picker chatPickerList
	picker.reset()
	query := ""
	load := func(offset int) {
		q := query
		manageJob(m, func(ctx context.Context) (model.PeoplePage, error) {
			return s.CommunityPeople(ctx, c.ID, kind, q, offset)
		}, func(next model.PeoplePage, err error, l localization.Catalog) {
			if err != nil {
				m.failed(err, l)
				return
			}
			if offset != 0 {
				next.People = append(page.People, next.People...)
			}
			page = next
		})
	}
	v.reload = func() { load(0) }
	v.reload()
	v.update = func(gtx layout.Context, l localization.Catalog) {
		if text := strings.TrimSpace(picker.search.Text()); text != query {
			query = text
			v.reload()
			v.soft = true
		}
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		var rows []layout.Widget
		switch {
		case kind == model.Administrators && c.Can(model.AdminGrant):
			rows = append(rows, v.row("add", iconAddAccount, l.T("manage.promote"), "", func() { m.communityPeople(s, c, model.Promote) }))
		case kind == model.Blacklist:
			rows = append(rows, v.row("add", iconBlock, l.T("community.ban"), "", func() { m.communityPeople(s, c, model.RestrictionPicker) }))
		}
		if kind != model.Administrators {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions { return manageSearch(gtx, &picker.search, &picker.clear, l) })
		}
		count := 0
		for _, p := range page.People {
			var action func()
			sub := ""
			if p.Owner {
				sub = l.T("manage.owner")
			}
			switch kind {
			case model.Administrators, model.Promote:
				if kind == model.Promote && (p.Admin || p.Self) {
					continue
				}
				if c.CanEditCommunityAdmin(p) {
					action = func() { m.communityRights(s, c, p, kind == model.Promote) }
				}
			default:
				if p.Self || p.Admin {
					continue
				}
				action = func() { m.communityBan(s, c, p, kind == model.RestrictionPicker, l) }
			}
			count++
			rows = append(rows, v.row(strconv.FormatInt(p.Chat.ID, 10), iconGroups, p.Chat.Title, sub, action))
		}
		if page.More {
			rows = append(rows, v.row("more", iconAddNews, l.T("manage.loadMore"), "", func() { load(page.Offset) }))
		} else if count == 0 {
			rows = append(rows, manageHint(l.T("community.empty")))
		}
		return manageColumn(gtx, v.card(0, rows...))
	}
}

func (m *managePage) communityRights(s model.CommunityManager, c model.Community, p model.ChannelPerson, promote bool) {
	v := m.push("community.rights")
	mask := c.CommunityGrant()
	rights := p.Rights
	if promote {
		rights = mask &^ model.AdminGrant
	}
	save := func(grant model.AdminRights) {
		manageWrite(m, func(ctx context.Context) error { return s.SetCommunityAdmin(ctx, c.ID, p, grant) }, func(err error, l localization.Catalog) {
			if err != nil {
				m.toast(err, l)
				return
			}
			m.back()
			if promote {
				m.back()
			}
			m.top().reload()
		})
	}
	v.valid = func() bool { return rights != 0 && rights != p.Rights }
	v.apply = func() { save(rights) }
	v.update = func(gtx layout.Context, l localization.Catalog) {
		for _, t := range v.toggles {
			t.Update(gtx)
		}
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		rows := []layout.Widget{manageHint(p.Chat.Title)}
		for _, item := range []struct {
			flag model.AdminRights
			key  string
		}{{model.AdminInfo, "info"}, {model.AdminLinked, "linked"}, {model.AdminBlock, "block"}, {model.AdminGrant, "grant"}} {
			var set func(bool)
			if mask&item.flag != 0 {
				set = func(on bool) {
					if on {
						rights |= item.flag
					} else {
						rights &^= item.flag
					}
				}
			}
			rows = append(rows, v.toggle(item.key, l.T("community."+item.key), rights&item.flag != 0, set))
		}
		if p.Admin {
			rows = append(rows, v.row("remove", iconBlock, l.T("manage.removeAdmin"), "", func() {
				m.ask(l.Format("manage.removeAdminAsk", map[string]string{"user": p.Chat.Title}), l.T("manage.removeAdmin"), func() { save(0) })
			}))
		}
		return manageColumn(gtx, v.card(0, rows...))
	}
}

func (m *managePage) communityBan(s model.CommunityManager, c model.Community, p model.ChannelPerson, ban bool, l localization.Catalog) {
	submit := func() {
		manageWrite(m, func(ctx context.Context) error { return s.SetCommunityBan(ctx, c.ID, p.Chat.ID, ban) }, func(err error, l localization.Catalog) {
			if err != nil {
				m.toast(err, l)
				return
			}
			if ban {
				m.back()
			}
			m.top().reload()
		})
	}
	if !ban {
		m.ask(l.Format("community.unbanAsk", map[string]string{"user": p.Chat.Title}), l.T("community.unban"), submit)
		return
	}
	manageJob(m, func(ctx context.Context) (model.CommunityBanImpact, error) {
		return s.CommunityBanImpact(ctx, c.ID, p.Chat.ID)
	}, func(impact model.CommunityBanImpact, err error, l localization.Catalog) {
		if err != nil {
			m.toast(err, l)
			return
		}
		m.ask(l.Format("community.banAsk", map[string]string{"user": p.Chat.Title, "joined": settingrules.GroupDigits(impact.Joined), "owned": settingrules.GroupDigits(impact.Owned)}), l.T("community.ban"), submit)
	})
}
