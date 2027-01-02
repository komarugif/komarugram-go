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
	"komarugram/internal/messenger/settingrules"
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
	if b.CanEditPermissions() {
		rows = append(rows, v.row("permissions", iconPrivacy, m.text(l, "permissions"), permissionFraction(m.original.PermissionCount()), func() { m.permissions() }))
	}
	if b.Can(model.AdminAdd) {
		rows = append(rows, v.row("links", iconLink, l.T("manage.links"), settingrules.GroupDigits(b.Links), func() { m.invites(0) }))
	}
	if b.CanList(model.Administrators) {
		rows = append(rows, v.row("admins", iconAdmins, l.T("manage.admins"), settingrules.GroupDigits(b.Admins), func() { m.people(model.Administrators) }))
	}
	if b.CanList(model.Subscribers) {
		rows = append(rows, v.row("members", iconGroups, m.text(l, "subscribers"), settingrules.GroupDigits(b.Members), func() { m.people(model.Subscribers) }))
	}
	if b.Can(model.AdminAdd) && b.Requests > 0 {
		rows = append(rows, v.row("requests", iconRequests, m.text(l, "requests"), settingrules.GroupDigits(b.Requests), func() { m.importers(nil, true) }))
	}
	if b.Group() && (!b.Gigagroup || !b.CanList(model.Blacklist)) {
		return rows
	}
	return append(rows, v.row("blacklist", iconBlock, m.text(l, "blacklist"), settingrules.GroupDigits(b.Kicked), func() { m.people(model.Blacklist) }))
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
	parent          *peoplePage
	directory       model.GroupDirectory
	self            model.ChannelPerson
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
	p := m.newPeople(k, m.store.(model.ChannelPeople))
	p.reload()
	return p
}

func (m *managePage) newPeople(k model.PeopleKind, store model.ChannelPeople) *peoplePage {
	v := m.push([]string{"subscribers", "admins", "blacklist", "promote", "invite", "exceptions", "addException"}[k])
	p := &peoplePage{manageSection: v, m: m, store: store, kind: k, buttons: map[int64]*personButtons{}}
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
	m, q, id := p.m, p.query, p.m.id
	manageJob(m, func(ctx context.Context) (model.PeoplePage, error) {
		if delay {
			select {
			case <-ctx.Done():
				return model.PeoplePage{}, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
		return p.store.People(ctx, id, p.kind, q, offset)
	}, func(page model.PeoplePage, err error, l localization.Catalog) {
		if err != nil {
			m.failed(err, l)
			return
		}
		if offset == 0 && q == "" {
			p.maximum = page.Max
			if p.directory != nil && p.self.Member {
				p.people = append(p.people, p.self)
			}
		}
		p.more, p.offset = page.More, page.Offset
		seen := map[int64]bool{}
		for _, a := range p.people {
			seen[a.Chat.ID] = true
		}
		before := len(p.people)
		candidates := 0
		for _, a := range page.People {
			if p.kind == model.RestrictionPicker && (!m.draft.CanRestrict(a) || a.Restricted) {
				continue
			}
			if p.kind == model.Promote && m.draft.Group() && !m.draft.Editable(a) {
				continue
			}
			candidates++
			if !seen[a.Chat.ID] {
				p.people = append(p.people, a)
				seen[a.Chat.ID] = true
			}
		}
		if offset > 0 && candidates > 0 && len(p.people) == before {
			// The same people once more: Telegram has no others, and the
			// end of the list would ask for them for ever.
			p.more = false
		}
	})
	p.soft = delay || more
}

func (p *peoplePage) edit(gtx layout.Context, l localization.Catalog) {
	if p.directory != nil {
		if p.job == nil && p.m.revision != p.directory.ManageRevision(p.m.id) {
			p.reload()
			return
		}
		if !p.m.draft.CanList(model.Subscribers) {
			return
		}
	}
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

// Group options commit immediately. Keep the last confirmed value until
// Telegram accepts the write, independently of any changes on the home page.
func (p *peoplePage) groupOption(k model.GroupOption, l localization.Catalog) layout.Widget {
	m, b := p.m, p.m.draft
	key, on := "hideMembers", b.MembersHidden
	if k == model.AggressiveAntiSpam {
		key, on = "antiSpam", b.AntiSpam
	}
	hint := m.text(l, key+"Hint")
	var set func(bool)
	if b.CanSetGroupOption(k, !on) {
		set = func(value bool) {
			if p.job != nil {
				return
			}
			manageWrite(m, func(ctx context.Context) error {
				return p.store.SetGroupOption(ctx, m.id, k, value)
			}, func(err error, l localization.Catalog) {
				if err != nil {
					m.toast(err, l)
					return
				}
				m.draft.SetGroupOption(k, value)
				m.original.SetGroupOption(k, value)
			})
		}
	} else if !on && b.Members < b.Limits.AntiSpamMin {
		hint = strings.ReplaceAll(l.Count("manage_group.antiSpamMin", b.Limits.AntiSpamMin, nil), "**", "")
	} else {
		hint = m.text(l, "antiSpamRight")
	}
	return p.card(0, p.toggle(key, m.text(l, key), on, set), manageHint(hint))
}

func (p *peoplePage) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	m, v := p.m, p.manageSection
	b := m.draft
	var rows []layout.Widget
	switch p.kind {
	case model.Administrators:
		if b.ShowsGroupOption(model.AggressiveAntiSpam) {
			rows = append(rows, p.groupOption(model.AggressiveAntiSpam, l))
		}
		if b.CanList(model.Promote) {
			rows = append(rows, v.row("add", iconAddAccount, l.T("manage.promote"), "", func() { p.picker(model.Promote) }))
		}
	case model.Subscribers:
		if p.directory != nil {
			if !b.CanList(model.Subscribers) {
				return p.hiddenMembers(gtx, l)
			}
			break
		}
		if b.ShowsGroupOption(model.HideMembers) {
			rows = append(rows, p.groupOption(model.HideMembers, l))
		}
		if b.CanAddMembers() && b.Members < p.maximum {
			rows = append(rows, v.row("add", iconAddAccount, m.text(l, "invite"), "", func() { p.picker(model.Invite) }))
		}
	case model.Exceptions:
		if b.CanList(model.RestrictionPicker) {
			rows = append(rows, v.row("add", iconAddAccount, m.text(l, "addException"), "", func() { p.picker(model.RestrictionPicker) }))
		}
	case model.Blacklist:
		rows = append(rows, manageHint(m.text(l, "blocked")))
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
					return manageHint(m.text(l, "partial"))(gtx)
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
				key := "pickBans"
				if p.bans.unblock {
					key = "pickUnbans"
				}
				return manageHint(m.text(l, key))(gtx)
			}
			if p.job != nil && len(p.people) == 0 {
				gtx = gtx.Disabled()
			}
			return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if p.bans.next.Clicked(gtx) {
					p.confirmBans(l)
				}
				return tonalButton(gtx, &p.bans.next, p.banAction(l), len(p.bans.picked))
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
	b := p.buttons[a.Chat.ID]
	if b == nil {
		b = new(personButtons)
		p.buttons[a.Chat.ID] = b
	}
	if p.kind == model.Subscribers {
		return p.memberRow(gtx, l, a, b)
	}
	detail := ""
	if a.Owner {
		detail = l.T("manage.owner")
	} else if m.draft.Group() && a.Admin {
		if p.kind != model.Administrators || a.Rank == "" {
			detail = m.text(l, "admin")
		}
	} else if a.By != "" {
		key := "by"
		if a.Banned {
			key = "kicked"
		}
		if a.Restricted && m.draft.Group() {
			key = "restrictedBy"
		}
		detail = m.format(l, key, map[string]string{"user": a.By})
	}
	if p.kind == model.Exceptions {
		detail = restrictionUntil(l, a.Restrictions.Until)
		if a.By != "" {
			detail += " · " + a.By
		}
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
	if b.open.Clicked(gtx) {
		switch p.kind {
		case model.Administrators:
			p.rights(a)
		case model.Promote, model.Invite:
			p.choose(a, l)
		default:
			if m.draft.CanRestrict(a) {
				p.restrict(a)
			} else {
				m.profile(a.Chat)
			}
		}
	}
	// Asked for before the buttons are drawn, which take their clicks.
	asked := b.more.Clicked(gtx)
	if b.remove.Clicked(gtx) {
		p.removePerson(a, l)
	}
	d := personRow(gtx, l, a.Chat, detail, m.info.drawAvatar, &b.open, func(gtx layout.Context) layout.Dimensions {
		switch {
		case p.kind == model.Administrators || m.draft.Group() && (p.kind == model.Exceptions || p.kind == model.Blacklist):
			return navigationButtonColor(gtx, &b.more, iconMore, l.T("manage.menu"), scheme(gtx).SurfaceVariant.OnColor)
		case p.removable(a):
			return textButton(gtx, &b.remove, l.T("manage.kick"))
		}
		return layout.Dimensions{}
	})
	if (p.kind <= model.Blacklist || p.kind == model.Exceptions) && (b.context(gtx, d.Size) || asked) {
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
	p.m.ask(p.personText(l, "unlistAsk", a), p.banAction(l), func() { p.change(a, model.UnbanSubscriber, 0, nil) })
}

func (p *peoplePage) actions(a model.ChannelPerson, l localization.Catalog) {
	m := p.m
	items := []manageAction{{iconProfile, l.T("manage.profile"), func() { m.profile(a.Chat) }}}
	if m.original.CanEditTag(a) {
		key := "editMemberTag"
		if a.Self {
			key = "editMyTag"
		}
		icon := iconEdit
		if a.Rank == "" {
			key = "addMemberTag"
			if a.Self {
				key = "addMyTag"
			}
			icon = iconAddNews
		}
		items = append(items, manageAction{icon, m.text(l, key), func() { p.editTag(a) }})
	}
	if m.draft.Allows(a, model.GrantAdmin) {
		name := "promote"
		if a.Admin {
			name = "rights"
		} else if m.draft.Group() {
			name = "promoteAction"
		}
		items = append(items, manageAction{iconAdmins, m.text(l, name), func() { p.rights(a) }})
	}
	if m.draft.Allows(a, model.RemoveAdmin) {
		items = append(items, manageAction{iconDelete, l.T("manage.removeAdmin"), func() { p.demote(a, l) }})
	}
	if m.draft.CanRestrict(a) {
		items = append(items, manageAction{iconPrivacy, m.text(l, "restrict"), func() { p.restrict(a) }})
	}
	if p.kind == model.Exceptions && m.draft.Allows(a, model.ClearException) {
		items = append(items, manageAction{iconDelete, m.text(l, "clearException"), func() { p.clearException(a, l) }})
	}
	if p.kind == model.Blacklist && m.draft.Group() && a.Chat.Kind == model.KindUser && m.draft.CanAddMembers() && m.draft.Allows(a, model.UnbanSubscriber) {
		items = append(items, manageAction{iconAddAccount, m.text(l, "addBack"), func() { p.addBack(a, l) }})
	}
	if p.removable(a) {
		text := "remove"
		if p.kind == model.Blacklist {
			text = "unlist"
		}
		items = append(items, manageAction{iconBlock, m.text(l, text), func() { p.removePerson(a, l) }})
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
		if m.draft.Group() && !a.Member && !m.draft.CanAddMembers() {
			m.info.modal.Toast(m.text(l, "cantInvite"))
			return
		}
		if !m.draft.Editable(a) || a.Banned && !m.draft.Can(model.AdminBlock) {
			m.info.modal.Toast(l.T("manage.readonly"))
			return
		}
		next := func() {
			if p.kind == model.Invite {
				if a.Member {
					message := l.T("manage.readonly")
					if m.draft.Group() {
						message = m.text(l, "alreadyMember")
					}
					m.info.modal.Toast(message)
					return
				}
				p.change(a, model.InviteSubscriber, 0, nil)
				return
			}
			p.rights(a)
		}
		if a.Banned {
			m.ask(p.personText(l, "unbanAsk", a), l.T("blocked.unblock"), func() { p.change(a, model.UnbanSubscriber, 0, func() { a.Banned = false; next() }) })
			return
		}
		next()
	})
}

func (p *peoplePage) personText(l localization.Catalog, key string, a model.ChannelPerson) string {
	return p.m.format(l, key, map[string]string{"user": a.Chat.Title})
}

func (p *peoplePage) demote(a model.ChannelPerson, l localization.Catalog) {
	p.m.ask(p.personText(l, "removeAdminAsk", a), l.T("manage.removeAdmin"), func() { p.change(a, model.RemoveAdmin, 0, nil) })
}

func (p *peoplePage) ban(a model.ChannelPerson, l localization.Catalog) {
	m := p.m
	if !m.draft.Editable(a) || a.Admin && !m.draft.Can(model.AdminGrant) {
		m.info.modal.Toast(l.T("manage.readonly"))
		return
	}
	text := p.personText(l, "kickAsk", a)
	if m.original.Kind != model.BasicGroup {
		text += "\n" + m.text(l, "banWarning")
	}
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
				m.confirmInviteLink(a.Chat, model.OutgoingMessage{RandomID: randomMessageID(), Text: link}, l)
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
			if a.Restricted {
				b.Restricted = max(0, b.Restricted-1)
			}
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
			if b.Kind != model.BasicGroup {
				b.Kicked++
			}
			if a.Restricted {
				b.Restricted = max(0, b.Restricted-1)
			}
			if a.Member {
				b.Members = max(0, b.Members-1)
			}
		case model.ClearException:
			b.Restricted = max(0, b.Restricted-1)
		case model.UnbanSubscriber:
			b.Kicked = max(0, b.Kicked-1)
		}
		m.original.Restricted = b.Restricted
		m.original.Admins, m.original.Members, m.original.Kicked = b.Admins, b.Members, b.Kicked
		if action == model.BanSubscriber && b.Kind != model.BasicGroup {
			p.offerRestore(a, model.GroupRestrictions{Flags: model.RestrictView})
		}
		if after != nil {
			after()
			return
		}
		if m.top() == p.manageSection && (action == model.BanSubscriber || action == model.UnbanSubscriber) {
			p.removePeople([]int64{a.Chat.ID})
			return
		}
		p.returnToList()
	})
}

// A missing invitee is already the recipient, even without a dialog.
// Keep the original message ID if the user retries after a send error.
func (m *managePage) confirmInviteLink(to model.Chat, msg model.OutgoingMessage, l localization.Catalog) {
	sender, ok := m.info.source.(model.MessageSender)
	if !ok {
		m.info.modal.Toast(l.T("history.forward_failed"))
		return
	}
	prompt := l.Format("manage.missing", map[string]string{"user": l.ChatTitle(to), "url": msg.Text})
	m.ask(prompt, l.T("composer.send"), func() {
		manageWrite(m, func(ctx context.Context) error { return sender.Send(ctx, to.ID, msg) }, func(err error, l localization.Catalog) {
			if err != nil {
				m.confirmInviteLink(to, msg, l)
				m.question.Toast(forwardErrorText(err, l))
				return
			}
			m.info.modal.Toast(l.T("folder_links.sent"))
		})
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
	// Rights are saved immediately. The home draft may still be turning
	// topics on or off, which changes the mask of editable rights.
	rules := m.draft
	if rules.Group() {
		rules.Forum = m.original.Forum
		rules.Username, rules.Names = m.original.Username, m.original.Names
	}
	r := rules.InitialAdminRights(a)
	shared := rules.SharedAdminRights()
	edit := m.draft.Allows(a, model.GrantAdmin)
	if edit {
		v.apply = func() {
			save := func() {
				grant := func() { p.change(a, model.GrantAdmin, r, nil) }
				if m.original.Kind == model.BasicGroup && m.original.AdminGrantFor(a, r) != model.BasicAdminRights {
					m.upgrade(grant)
					return
				}
				grant()
			}
			if a.Member {
				save()
				return
			}
			l := v.catalog
			m.ask(p.personText(l, "addAdminAsk", a), l.T("manage.promote"), save)
		}
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		title := a.Chat.Title
		if m.draft.Group() && a.Admin && a.By != "" {
			title += "\n" + l.Format("manage.by", map[string]string{"user": a.By})
		}
		cards := []layout.Widget{manageHint(title)}
		if m.draft.Group() && !edit {
			cards = append(cards, manageHint(l.T("manage.readonly")))
		}
		for group, section := range rules.AdminSections() {
			var rows []layout.Widget
			for _, flag := range section {
				key := adminRightKey[flag]
				var set func(bool)
				if flag == model.AdminAdd && m.draft.Group() && m.draft.Restrictions.Flags&model.RestrictInvite == 0 {
					key = "inviteLink"
				}
				if edit && m.draft.Can(flag) && shared&flag == 0 {
					set = func(on bool) {
						if on {
							r |= flag
						} else {
							r &^= flag
						}
					}
				}
				rows = append(rows, v.toggle(key, m.text(l, key), r&flag != 0, set))
				if m.draft.Group() && edit && set == nil {
					reason := "cantEdit"
					if shared&flag != 0 {
						reason = "forAll"
					}
					rows = append(rows, manageHint(m.text(l, reason)))
				}
			}
			cards = append(cards, v.card(group, rows...))
		}
		if m.draft.Allows(a, model.RemoveAdmin) {
			cards = append(cards, v.card(4, v.row("remove", iconDelete, l.T("manage.removeAdmin"), "", func() { p.demote(a, l) })))
		}
		return manageColumn(gtx, cards...)
	}
}
