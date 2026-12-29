// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"strings"
	"time"

	"gio-mw/wdk"
	"gio-mw/wdk/keynav"
	"gio-mw/widget/checkbox"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type manageAction struct {
	icon wdk.IconWidget
	text string
	do   func()
}

type manageMenu struct {
	menu                 contextMenu
	actions              []manageAction
	buttons              []surface
	dismiss, panel, area byte
	at                   image.Point
	open                 bool
}

func (menu *manageMenu) show(items ...manageAction) {
	menu.menu = contextMenu{}
	menu.actions = items
	menu.buttons = make([]surface, len(items))
	menu.open = true
}

func (menu *manageMenu) update(gtx layout.Context) bool {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &menu.area, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			menu.at = e.Position.Round()
		}
	}
	if !menu.open {
		return false
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &menu.dismiss, Kinds: pointer.Press}, key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, isKey := ev.(key.Event); !isKey || e.State == key.Press {
			menu.open = false
			return true
		}
	}
	for i, a := range menu.actions {
		if menu.buttons[i].Clicked(gtx) {
			menu.open = false
			a.do()
			break
		}
	}
	return true
}

func (menu *manageMenu) layout(gtx layout.Context) {
	if !menu.open {
		pass := pointer.PassOp{}.Push(gtx.Ops)
		area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
		event.Op(gtx.Ops, &menu.area)
		area.Pop()
		pass.Pop()
		return
	}
	items := make([]infoMenuItem, len(menu.actions))
	for i, a := range menu.actions {
		items[i] = infoMenuItem{item: &menu.buttons[i], icon: a.icon, text: a.text}
	}
	layoutActionMenu(gtx, &menu.menu, true, menu.at, &menu.dismiss, &menu.panel, items, nil, 0, nil)
}

type personButtons struct {
	open, more, remove, accept, reject surface
	hold                               menuPress
}

// context tells whether the row drawn, of size, is asked for its menu: by the
// mouse's right button, or by a finger held on it.
func (b *personButtons) context(gtx layout.Context, size image.Point) bool {
	pass := pointer.PassOp{}.Push(gtx.Ops)
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	event.Op(gtx.Ops, &b.hold)
	area.Pop()
	pass.Pop()
	_, asked := b.hold.Update(gtx, &b.hold)
	return asked
}

func (m *managePage) peopleRows(l localization.Catalog) []layout.Widget {
	v, b := m.top(), m.draft
	var rows []layout.Widget
	if b.Can(model.AdminAdd) {
		rows = append(rows, v.row("links", iconLink, l.T("manage.links"), groupDigits(b.Links), func() { m.invites(0) }))
	}
	if !b.Group() {
		rows = append(rows, v.row("admins", iconAdmins, l.T("manage.admins"), groupDigits(b.Admins), func() { m.people(model.Administrators) }))
		if b.Creator || b.CanViewMembers {
			rows = append(rows, v.row("members", iconGroups, l.T("manage.subscribers"), groupDigits(b.Members), func() { m.people(model.Subscribers) }))
		}
	}
	if b.Can(model.AdminAdd) && b.Requests > 0 {
		rows = append(rows, v.row("requests", iconRequests, m.text(l, "requests"), groupDigits(b.Requests), func() { m.importers(nil, true) }))
	}
	if b.Group() {
		return rows
	}
	return append(rows, v.row("blacklist", iconBlock, l.T("manage.blacklist"), groupDigits(b.Kicked), func() { m.people(model.Blacklist) }))
}

type peoplePage struct {
	*manageSection
	// bans picks several at once, while selecting is checked; nil where
	// nobody may be removed.
	bans            *banPicker
	selecting       *checkbox.Checkboxes[string]
	m               *managePage
	store           model.ChannelPeople
	kind            model.PeopleKind
	people          []model.ChannelPerson
	buttons         map[int64]*personButtons
	search          widget.Editor
	clear           searchClear
	keys            keynav.Keys
	query           string
	offset, maximum int
	more            bool
}

func (m *managePage) people(k model.PeopleKind) *peoplePage {
	v := m.push([]string{"subscribers", "admins", "blacklist", "promote", "invite"}[k])
	p := &peoplePage{manageSection: v, m: m, store: m.store.(model.ChannelPeople), kind: k, buttons: map[int64]*personButtons{}}
	if (k == model.Subscribers || k == model.Blacklist) && m.draft.Can(model.AdminBlock) {
		p.bans = &banPicker{unblock: k == model.Blacklist}
		p.bans.list.reset()
		p.bans.clear()
		p.selecting = checkbox.NewCheckboxes([]string{"select"}, nil, func([]string) { p.bans.clear() })
	}
	p.search.SingleLine = true
	v.listBody = true
	v.scroll.list.Axis = layout.Vertical
	v.reload = func() { p.load(false, false) }
	v.body = p.layout
	v.update = p.edit
	v.reload()
	return p
}

func (p *peoplePage) load(more, delay bool) {
	offset := 0
	if more {
		offset = p.offset
	} else {
		p.offset = 0
		p.more = false
		p.people = nil
		p.scroll.list.Position = layout.Position{}
	}
	m, q := p.m, p.query
	manageJob(m, func(ctx context.Context) (model.PeoplePage, error) {
		if delay {
			select {
			case <-ctx.Done():
				return model.PeoplePage{}, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
		return p.store.People(ctx, m.id, p.kind, q, offset)
	}, func(page model.PeoplePage, err error, l localization.Catalog) {
		if err != nil {
			m.failed(err, l)
			return
		}
		if offset == 0 && q == "" {
			p.maximum = page.Max
		}
		p.more, p.offset = page.More, page.Offset
		seen := map[int64]bool{}
		for _, a := range p.people {
			seen[a.Chat.ID] = true
		}
		before := len(p.people)
		for _, a := range page.People {
			if !seen[a.Chat.ID] {
				p.people = append(p.people, a)
				seen[a.Chat.ID] = true
			}
		}
		if len(page.People) > 0 && len(p.people) == before {
			// The same people once more: Telegram has no others, and the
			// end of the list would ask for them for ever.
			p.more = false
		}
	})
	p.soft = delay || more
}

func (p *peoplePage) edit(gtx layout.Context, l localization.Catalog) {
	if p.keys.Entered(fieldSubmitted(gtx, &p.search)) && len(p.people) > 0 {
		p.keys.EnterFirst()
	}
	if q := strings.TrimSpace(p.search.Text()); q != p.query {
		p.query = q
		p.load(false, true)
		return
	}
	pos := p.scroll.list.Position
	if p.more && p.job == nil && pos.First+pos.Count >= len(p.people)-2 {
		p.load(true, false)
	}
}

func (p *peoplePage) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	m, v := p.m, p.manageSection
	b := m.draft
	var rows []layout.Widget
	switch p.kind {
	case model.Administrators:
		if b.Can(model.AdminGrant) {
			rows = append(rows, v.row("add", iconAddAccount, l.T("manage.promote"), "", func() { m.people(model.Promote) }))
		}
	case model.Subscribers:
		if b.Can(model.AdminAdd) && b.Members < p.maximum {
			rows = append(rows, v.row("add", iconAddAccount, l.T("manage.invite"), "", func() { m.people(model.Invite) }))
		}
	case model.Blacklist:
		rows = append(rows, manageHint(l.T("manage.blocked")))
	}
	return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				return manageSearch(gtx, &p.search, &p.clear, l)
			})
			if p.bans != nil {
				p.selecting.Update(gtx)
				rows = append(rows, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return p.selecting.Layout(gtx, map[string]string{"select": l.T("manage.selecting")})
					})
				})
			}
			return manageColumn(gtx, rows...)
		}), layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if p.job != nil && len(p.people) == 0 {
				return m.info.loader.page(gtx, l)
			}
			person := func(gtx layout.Context, i int) layout.Dimensions {
				if i < len(p.people) {
					return p.rowPerson(gtx, l, p.people[i])
				}
				if len(p.people) == 0 {
					return manageHint(l.T("manage.empty"))(gtx)
				}
				if !p.more && p.query == "" && p.kind == model.Subscribers && len(p.people) < b.Members {
					return manageHint(l.T("manage.partial"))(gtx)
				}
				return layout.Dimensions{}
			}
			return p.keys.Field(gtx, &p.search, func(gtx layout.Context) layout.Dimensions {
				return p.scroll.list.Layout(gtx, len(p.people)+1, person)
			})
		}), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !p.picking() {
				return layout.Dimensions{}
			}
			if len(p.bans.picked) == 0 {
				key := "manage.pickBans"
				if p.bans.unblock {
					key = "manage.pickUnbans"
				}
				return manageHint(l.T(key))(gtx)
			}
			if p.job != nil && len(p.people) == 0 {
				gtx = gtx.Disabled()
			}
			return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if p.bans.next.Clicked(gtx) {
					p.confirmBans(l)
				}
				return tonalButton(gtx, &p.bans.next, l.T("manage.kick"), len(p.bans.picked))
			})
		}))
	})
}

func (m *managePage) profile(c model.Chat) {
	p := m.info
	p.openStep(p.step(), func() {
		p.OpenOver(c, func() {
			leave := func() { p.Close(); p.manageOpen(c, false) }
			if !p.leaveDraft(leave) {
				leave()
			}
		})
	})
}

// leaveDraft goes back to the channel whose edits are not saved, under the
// profile shown, and asks about them there; exit goes on without them. It
// reports false when there are none.
func (p *chatInfo) leaveDraft(exit func()) bool {
	draft := func(s infoStep) bool { return s.manage != nil && s.manage.dirty() }
	if !slices.ContainsFunc(p.steps, draft) {
		return false
	}
	for !draft(infoStep{manage: p.manage}) {
		if !p.stepBack() {
			return false
		}
	}
	p.manage.leave(exit)
	p.invalidate()
	return true
}

func (p *peoplePage) rowPerson(gtx layout.Context, l localization.Catalog, a model.ChannelPerson) layout.Dimensions {
	m := p.m
	detail := ""
	if a.Owner {
		detail = l.T("manage.owner")
	} else if a.By != "" {
		key := "by"
		if a.Banned {
			key = "kicked"
		}
		detail = l.Format("manage."+key, map[string]string{"user": a.By})
	}
	if m.draft.Group() && a.Rank != "" {
		if detail != "" {
			detail += " · "
		}
		detail += a.Rank
	}
	if p.picking() {
		return p.bans.row(gtx, m, a, detail, l)
	}
	b := p.buttons[a.Chat.ID]
	if b == nil {
		b = new(personButtons)
		p.buttons[a.Chat.ID] = b
	}
	if b.open.Clicked(gtx) {
		switch p.kind {
		case model.Administrators:
			p.rights(a)
		case model.Promote, model.Invite:
			p.choose(a, l)
		default:
			m.profile(a.Chat)
		}
	}
	// Asked for before the buttons are drawn, which take their clicks.
	asked := b.more.Clicked(gtx)
	if b.remove.Clicked(gtx) {
		p.removePerson(a, l)
	}
	d := personRow(gtx, l, a.Chat, detail, m.info.drawAvatar, &b.open, func(gtx layout.Context) layout.Dimensions {
		switch {
		case p.kind == model.Administrators:
			return navigationButtonColor(gtx, &b.more, iconMore, l.T("manage.menu"), scheme(gtx).SurfaceVariant.OnColor)
		case p.removable(a):
			return textButton(gtx, &b.remove, l.T("manage.kick"))
		}
		return layout.Dimensions{}
	})
	if p.kind <= model.Blacklist && (b.context(gtx, d.Size) || asked) {
		p.actions(a, l)
	}
	return d
}

// manageSearch is the search over a list, and the space between them.
func manageSearch(gtx layout.Context, field *widget.Editor, clear *searchClear, l localization.Catalog) layout.Dimensions {
	return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		layoutDialogSearch(gtx, field, clear, l)
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(searchFieldHeight))}
	})
}

// picking tells whether a click on a person selects them.
func (p *peoplePage) picking() bool { return p.bans != nil && checked(p.selecting) }

// removable tells whether a may be taken off the list shown.
func (p *peoplePage) removable(a model.ChannelPerson) bool {
	return p.bans != nil && p.bans.canPick(p.m.draft, a)
}

// removePerson asks before a is taken off the list: out of the channel, or
// off its blacklist, where Telegram has no way back for one who left.
func (p *peoplePage) removePerson(a model.ChannelPerson, l localization.Catalog) {
	if p.kind == model.Subscribers {
		p.ban(a, l)
		return
	}
	p.m.ask(personText(l, "unlistAsk", a), l.T("manage.kick"), func() { p.change(a, model.UnbanSubscriber, 0, nil) })
}

func (p *peoplePage) actions(a model.ChannelPerson, l localization.Catalog) {
	m := p.m
	items := []manageAction{{iconProfile, l.T("manage.profile"), func() { m.profile(a.Chat) }}}
	if m.draft.Allows(a, model.GrantAdmin) {
		name := "promote"
		if a.Admin {
			name = "rights"
		}
		items = append(items, manageAction{iconAdmins, l.T("manage." + name), func() { p.rights(a) }})
	}
	if m.draft.Allows(a, model.RemoveAdmin) {
		items = append(items, manageAction{iconDelete, l.T("manage.removeAdmin"), func() { p.demote(a, l) }})
	}
	if p.removable(a) {
		text := "remove"
		if p.kind == model.Blacklist {
			text = "unlist"
		}
		items = append(items, manageAction{iconBlock, l.T("manage." + text), func() { p.removePerson(a, l) }})
	}
	m.menu.show(items...)
}

func (p *peoplePage) choose(a model.ChannelPerson, l localization.Catalog) {
	m := p.m
	manageJob(m, func(ctx context.Context) (model.ChannelPerson, error) {
		return p.store.ChannelPerson(ctx, m.id, a.Chat)
	}, func(a model.ChannelPerson, err error, l localization.Catalog) {
		if err != nil {
			m.toast(err, l)
			return
		}
		if !m.draft.Editable(a) || a.Banned && !m.draft.Can(model.AdminBlock) {
			m.info.modal.Toast(l.T("manage.readonly"))
			return
		}
		next := func() {
			if p.kind == model.Invite {
				if a.Member {
					m.info.modal.Toast(l.T("manage.readonly"))
					return
				}
				p.change(a, model.InviteSubscriber, 0, nil)
				return
			}
			p.rights(a)
		}
		if a.Banned {
			m.ask(personText(l, "unbanAsk", a), l.T("blocked.unblock"), func() { p.change(a, model.UnbanSubscriber, 0, func() { a.Banned = false; next() }) })
			return
		}
		next()
	})
}

func personText(l localization.Catalog, key string, a model.ChannelPerson) string {
	return l.Format("manage."+key, map[string]string{"user": a.Chat.Title})
}

func (p *peoplePage) demote(a model.ChannelPerson, l localization.Catalog) {
	p.m.ask(personText(l, "removeAdminAsk", a), l.T("manage.removeAdmin"), func() { p.change(a, model.RemoveAdmin, 0, nil) })
}

func (p *peoplePage) ban(a model.ChannelPerson, l localization.Catalog) {
	m := p.m
	if !m.draft.Editable(a) || a.Admin && !m.draft.Can(model.AdminGrant) {
		m.info.modal.Toast(l.T("manage.readonly"))
		return
	}
	text := personText(l, "kickAsk", a) + "\n" + l.T("manage.banWarning")
	if a.Admin {
		text += "\n" + l.T("manage.banAdmin")
	}
	m.ask(text, l.T("manage.kick"), func() {
		block := func() { p.change(a, model.BanSubscriber, 0, nil) }
		if a.Admin {
			p.change(a, model.RemoveAdmin, 0, func() { a.Admin = false; block() })
		} else {
			block()
		}
	})
}

func (p *peoplePage) change(a model.ChannelPerson, action model.PersonAction, r model.AdminRights, after func()) {
	m := p.m
	manageWrite(m, func(ctx context.Context) error { return p.store.ChangePerson(ctx, m.id, a, action, r) }, func(err error, l localization.Catalog) {
		if errors.Is(err, model.ErrInviteMissing) {
			link := m.draft.Permanent
			if link == "" && m.original.PublicName() != "" {
				link = "https://t.me/" + m.original.PublicName()
			}
			if link != "" {
				m.ask(l.T("manage.missing"), l.T("rich.share"), func() { m.pendingShare = link })
				return
			}
		}
		if err != nil {
			m.toast(err, l)
			return
		}
		b := &m.draft
		switch action {
		case model.GrantAdmin:
			if !a.Admin {
				b.Admins++
			}
			if !a.Member {
				b.Members++
			}
		case model.RemoveAdmin:
			b.Admins = max(0, b.Admins-1)
			p.dismissed(a.Chat.ID)
		case model.InviteSubscriber:
			b.Members++
		case model.BanSubscriber:
			b.Kicked++
			if a.Restricted {
				b.Restricted = max(0, b.Restricted-1)
			}
			if a.Member {
				b.Members = max(0, b.Members-1)
			}
		case model.UnbanSubscriber:
			b.Kicked = max(0, b.Kicked-1)
		}
		m.original.Restricted = b.Restricted
		m.original.Admins, m.original.Members, m.original.Kicked = b.Admins, b.Members, b.Kicked
		if after != nil {
			after()
			return
		}
		if m.top() == p.manageSection && (action == model.BanSubscriber || action == model.UnbanSubscriber) {
			p.removePeople([]int64{a.Chat.ID})
			return
		}
		for len(m.stack) > 2 {
			m.back()
		}
		m.top().reload()
	})
}

var adminRightKey = map[model.AdminRights]string{
	model.AdminInfo: "right0", model.AdminWelcome: "right1", model.AdminPost: "right2",
	model.AdminEditPosts: "right3", model.AdminDeletePosts: "right4",
	model.AdminPostStories: "right5", model.AdminEditStories: "right6", model.AdminDeleteStories: "right7",
	model.AdminAdd: "right8", model.AdminCalls: "right9", model.AdminDirect: "right10",
	model.AdminGrant: "right11", model.AdminBlock: "right12",
	model.AdminPinPosts: "pin", model.AdminAnonymous: "anonymous", model.AdminTopics: "topics", model.AdminRanks: "ranks",
}

func (p *peoplePage) rights(a model.ChannelPerson) {
	m := p.m
	v := m.push("rights")
	r := a.Rights
	if !a.Admin {
		r = m.draft.AdminMask() &^ (model.AdminGrant | model.AdminAnonymous)
		if !m.draft.Creator {
			r &= m.draft.Rights
		}
	}
	edit := m.draft.Allows(a, model.GrantAdmin)
	if edit {
		v.apply = func() {
			save := func() { p.change(a, model.GrantAdmin, r, nil) }
			if a.Member {
				save()
				return
			}
			l := v.catalog
			m.ask(personText(l, "addAdminAsk", a), l.T("manage.promote"), save)
		}
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		cards := []layout.Widget{manageHint(a.Chat.Title)}
		for group, section := range m.draft.AdminSections() {
			var rows []layout.Widget
			for _, flag := range section {
				key := adminRightKey[flag]
				var set func(bool)
				if edit && m.draft.Can(flag) {
					set = func(on bool) {
						if on {
							r |= flag
						} else {
							r &^= flag
						}
					}
				}
				rows = append(rows, v.toggle(key, m.text(l, key), r&flag != 0, set))
			}
			cards = append(cards, v.card(group, rows...))
		}
		if m.draft.Allows(a, model.RemoveAdmin) {
			cards = append(cards, v.card(4, v.row("remove", iconDelete, l.T("manage.removeAdmin"), "", func() { p.demote(a, l) })))
		}
		return manageColumn(gtx, cards...)
	}
}
