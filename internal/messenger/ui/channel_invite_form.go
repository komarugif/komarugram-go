// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"strconv"
	"time"

	"gio-mw/widget/radio"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func (p *invitePage) form(b model.ChannelInvite) {
	m := p.m
	isNew := b.URL == ""
	key := "editLink"
	if isNew {
		key = "createLink"
	}
	v := m.push(key)
	paid, approval := b.Price > 0, b.Approval
	title := manageField(b.Title, 32)
	amount, limit := manageField("", 10), manageField("", 5)
	date, clock := manageField("", 10), manageField("", 5)
	expires, uses := 0, 0
	if b.Expires != 0 {
		expires = -1
		t := time.Unix(int64(b.Expires), 0)
		date.editor.SetText(t.Format("2006-01-02"))
		clock.editor.SetText(t.Format("15:04"))
	}
	if b.Limit != 0 {
		uses = -1
		limit.editor.SetText(strconv.Itoa(b.Limit))
	}
	duration := radio.NewRadios([]int{0, 3600, 86400, 604800, -1}, expires, func(value int) { expires = value })
	count := radio.NewRadios([]int{0, 1, 10, 100, -1}, uses, func(value int) { uses = value })
	fixed := !isNew && paid
	price := func() int { n, _ := strconv.Atoi(amount.Text()); return n }
	maximum := func() int {
		if uses != -1 {
			return uses
		}
		n, _ := strconv.Atoi(limit.Text())
		return n
	}
	expiry := func() int {
		if expires == 0 {
			return 0
		}
		if expires > 0 {
			return int(time.Now().Unix()) + expires
		}
		t, err := time.ParseInLocation("2006-01-02 15:04", date.Text()+" "+clock.Text(), time.Local)
		if err != nil || !t.After(time.Now()) || t.Unix() > 1<<31-1 {
			return -1
		}
		return int(t.Unix())
	}
	v.valid = func() bool {
		return fixed || expiry() >= 0 && (!paid || price() > 0 && price() <= m.draft.Limits.SubscriptionMax) && (approval || uses != -1 || maximum() > 0)
	}
	v.apply = func() {
		edit := b
		edit.Title = title.Text()
		if !fixed {
			edit.Expires = expiry()
			edit.Approval = approval
			edit.Limit = 0
			if !approval {
				edit.Limit = maximum()
			}
			if paid {
				edit.Price = price()
			}
		}
		action := model.UpdateInvite
		if isNew {
			action = model.CreateInvite
		}
		p.write(action, edit)
	}
	v.update = func(gtx layout.Context, l localization.Catalog) {
		for _, f := range []*textField{title, amount, limit, date, clock} {
			f.Submitted(gtx)
		}
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		field := func(f *textField, key string, invalid bool) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions { return f.Layout(gtx, l.T("manage."+key), invalid) })
			}
		}
		cards := []layout.Widget{v.card(0, field(title, "linkName", false))}
		if fixed {
			return manageColumn(gtx, cards...)
		}
		var options []layout.Widget
		if isNew && !m.original.Group() && m.original.PublicName() == "" {
			options = append(options, v.toggle("paid", l.T("manage.paid"), paid, func(on bool) {
				paid = on
				if on {
					approval = false
				}
			}))
			if paid {
				options = append(options, field(amount, "amount", price() < 1 || price() > m.draft.Limits.SubscriptionMax), func(gtx layout.Context) layout.Dimensions { return giftPrice(gtx, int64(max(price(), 0))) })
			}
		}
		if !paid && (m.original.PublicName() == "" || m.original.JoinRequest) {
			options = append(options, v.toggle("approval", l.T("manage.approval"), approval, func(on bool) { approval = on }))
		}
		cards = append(cards, v.card(1, options...))
		duration.Update(gtx)
		dates := []layout.Widget{manageHint(l.T("manage.expires")), func(gtx layout.Context) layout.Dimensions {
			return duration.Layout(gtx, radio.LeadingKind, map[int]string{0: l.T("manage.never"), 3600: l.T("manage.hour"), 86400: l.T("manage.day"), 604800: l.T("manage.week"), -1: l.T("manage.customDate")})
		}}
		if expires == -1 {
			dates = append(dates, field(date, "date", expiry() < 0), field(clock, "time", expiry() < 0))
		}
		cards = append(cards, v.card(2, dates...))
		if !approval {
			count.Update(gtx)
			limits := []layout.Widget{manageHint(l.T("manage.limit")), func(gtx layout.Context) layout.Dimensions {
				return count.Layout(gtx, radio.LeadingKind, map[int]string{0: l.T("manage.unlimited"), 1: "1", 10: "10", 100: "100", -1: l.T("manage.custom")})
			}}
			if uses == -1 {
				limits = append(limits, field(limit, "limit", maximum() < 1))
			}
			cards = append(cards, v.card(3, limits...))
		}
		return manageColumn(gtx, cards...)
	}
}
