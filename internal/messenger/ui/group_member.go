// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"time"

	"gio-mw/widget/radio"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func (p *peoplePage) picker(kind model.PeopleKind) *peoplePage {
	child := p.m.people(kind)
	child.parent = p
	return child
}

// A group list can be several sections deep. Reopen just that list, keeping
// the draft in the permissions editor below it.
func (p *peoplePage) returnToList() {
	if p.parent != nil {
		p = p.parent
	}
	m := p.m
	for len(m.stack) > 1 && m.top() != p.manageSection {
		m.back()
	}
	if m.top() == p.manageSection {
		p.reload()
	}
}

func (p *peoplePage) clearException(a model.ChannelPerson, l localization.Catalog) {
	p.m.ask(p.personText(l, "clearAsk", a), p.m.text(l, "clearException"), func() { p.change(a, model.ClearException, 0, nil) })
}

func (p *peoplePage) addBack(a model.ChannelPerson, l localization.Catalog) {
	p.m.ask(p.personText(l, "addBackAsk", a), p.m.text(l, "addBack"), func() {
		p.change(a, model.UnbanSubscriber, 0, func() {
			// Even a refused invitation leaves the participant unblocked.
			p.removePeople([]int64{a.Chat.ID})
			a.Banned = false
			p.change(a, model.InviteSubscriber, 0, nil)
		})
	})
}

type memberEditor struct {
	permissionEditor
	page   *peoplePage
	person model.ChannelPerson
	// dismissed: an admin until now, which no undo makes them again.
	dismissed bool
}

// offerRestore offers to take back what was given to a, a person of the list.
func (p *peoplePage) offerRestore(a model.ChannelPerson, applied model.GroupRestrictions) {
	m := p.m
	if m.info.renderer == nil || m.info.renderer.restricted == nil {
		return
	}
	given := restrictionGiven{person: a, applied: applied}
	m.info.renderer.restricted(m.id, []restrictionGiven{given}, func() {
		if m.info.manage != m {
			return
		}
		b := &m.draft
		switch {
		case given.ban():
			b.Kicked = max(0, b.Kicked-1)
			if a.Restricted {
				b.Restricted++
			}
		case !a.Restricted:
			b.Restricted = max(0, b.Restricted-1)
		}
		m.original.Kicked, m.original.Restricted = b.Kicked, b.Restricted
		if m.top() == p.manageSection && !m.busy() {
			p.reload()
		}
	})
}

func (p *peoplePage) restrict(a model.ChannelPerson) *memberEditor {
	m := p.m
	v := m.push("memberPermissions")
	e := &memberEditor{permissionEditor: permissionEditor{
		m: m, permissionSwitches: permissionSwitches{manageSection: v, rules: m.original, value: a.Restrictions, personal: true, tell: m.tell},
	}, page: p, person: a}
	v.body = e.layout
	v.update = e.update
	v.valid = func() bool {
		return e.value.Flags.Expanded() != a.Restrictions.Flags.Expanded() ||
			e.value.Flags != 0 && e.value.Until != a.Restrictions.Until
	}
	v.apply = e.applyMember
	return e
}

func (e *memberEditor) applyMember() {
	a, m, p := e.person, e.m, e.page
	if e.value.Flags != 0 && e.value.Until != 0 && e.value.Until != a.Restrictions.Until &&
		!model.ValidRestrictionDate(time.Now(), time.Unix(int64(e.value.Until), 0)) {
		m.info.modal.Toast(m.text(e.catalog, "invalidTerm"))
		return
	}
	if m.original.Kind == model.BasicGroup {
		m.upgrade(func() { e.rules = m.original; e.applyMember() })
		return
	}
	if a.Admin {
		m.ask(p.personText(e.catalog, "restrictAdmin", a), m.text(e.catalog, "restrict"), func() {
			p.change(a, model.RemoveAdmin, 0, func() {
				e.person.Admin, e.person.Rank, e.person.Rights = false, "", 0
				e.dismissed = true
				e.applyMember()
			})
		})
		return
	}
	next := e.value
	if next.Flags == 0 {
		next.Until = 0
	}
	manageWrite(m, func(ctx context.Context) error {
		return p.store.SetMemberRestrictions(ctx, m.id, a, next)
	}, func(err error, l localization.Catalog) {
		if err != nil {
			m.toast(err, l)
			return
		}
		if (next.Flags != 0) != a.Restricted {
			if a.Restricted {
				m.draft.Restricted = max(0, m.draft.Restricted-1)
			} else {
				m.draft.Restricted++
			}
			m.original.Restricted = m.draft.Restricted
		}
		p.returnToList()
		if !e.dismissed {
			p.offerRestore(a, next)
		}
	})
}

func (e *memberEditor) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	p, m, a := e.page, e.m, e.person
	title := a.Chat.Title
	if a.Restricted && a.By != "" {
		title += " · " + m.format(l, "restrictedBy", map[string]string{"user": a.By})
	}
	var actions []layout.Widget
	if a.Restricted {
		actions = append(actions, e.row("clear", iconDelete, m.text(l, "clearException"), "", func() { p.clearException(a, l) }))
	}
	if m.draft.Allows(a, model.GrantAdmin) && !a.Admin {
		actions = append(actions, e.row("promote", iconAdmins, m.text(l, "promoteMember"), "", func() { p.rights(a) }))
	}
	if a.Member && (m.draft.Allows(a, model.BanSubscriber) || a.Admin && m.draft.CanRestrict(a)) {
		actions = append(actions, e.row("ban", iconBlock, m.text(l, "remove"), "", func() { p.ban(a, l) }))
	}
	return manageColumn(gtx, manageHint(title), e.controls(l),
		e.card(2, e.row("until", iconCalendar, m.text(l, "until"), restrictionUntil(l, e.value.Until), func() { e.term() })),
		e.card(3, actions...))
}

func restrictionUntil(l localization.Catalog, until int) string {
	if until == 0 || until == 1<<31-1 {
		return l.T("manage_group.forever")
	}
	return l.Format("manage_group.untilDate", map[string]string{"date": time.Unix(int64(until), 0).Format("02.01.2006 15:04")})
}

type restrictionTerm struct {
	*manageSection
	choice   *radio.Radios[string]
	calendar calendar
	clock    timePicker
	day      time.Time
}

func (e *memberEditor) term() *restrictionTerm {
	v := e.m.push("until")
	t := &restrictionTerm{manageSection: v}
	mode := "forever"
	t.day = time.Now().Add(24 * time.Hour)
	if e.value.Until != 0 && e.value.Until != 1<<31-1 {
		mode = "custom"
		t.day = time.Unix(int64(e.value.Until), 0)
	}
	t.clock.Set(t.day)
	t.choice = radio.NewRadios([]string{"forever", "day", "week", "custom"}, mode, nil)
	v.update = func(gtx layout.Context, l localization.Catalog) {
		t.choice.Update(gtx)
		if t.choice.GetValue() == "custom" {
			now := time.Now()
			t.day = t.calendar.Update(gtx, t.day, now.Add(30*time.Second), now.Add(model.MaxRestrictionTerm))
			if t.clock.Update(gtx) {
				v.apply()
			}
		}
	}
	v.apply = func() {
		now := time.Now()
		until := 0
		switch t.choice.GetValue() {
		case "day":
			until = int(now.Add(24 * time.Hour).Unix())
		case "week":
			until = int(now.Add(7 * 24 * time.Hour).Unix())
		case "custom":
			at, ok := t.clock.On(t.day)
			if !ok || !model.ValidRestrictionDate(now, at) || at.Unix() > 1<<31-1 {
				e.m.info.modal.Toast(e.m.text(v.catalog, "invalidTerm"))
				return
			}
			until = int(at.Unix())
			if until/60 == e.value.Until/60 {
				until = e.value.Until
			}
		}
		e.value.Until = until
		e.m.back()
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		var custom layout.Widget
		if t.choice.GetValue() == "custom" {
			now := time.Now()
			custom = v.card(1, func(gtx layout.Context) layout.Dimensions {
				return t.calendar.Layout(gtx, l, t.day, now.Add(30*time.Second), now.Add(model.MaxRestrictionTerm))
			}, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions { return t.clock.Layout(gtx, l) })
			})
		}
		return manageColumn(gtx, v.card(0, func(gtx layout.Context) layout.Dimensions {
			return t.choice.Layout(gtx, radio.LeadingKind, map[string]string{
				"forever": e.m.text(l, "forever"), "day": l.Count("manage_group.termDay", 1, nil), "week": l.Count("manage_group.termWeek", 1, nil), "custom": e.m.text(l, "customTerm"),
			})
		}), custom)
	}
	return t
}
