// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"gio-mw/widget/radio"
	"gioui.org/io/clipboard"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type typeEditor struct {
	*manageSection
	m       *managePage
	store   model.ChannelNames
	choice  *radio.Radios[bool]
	field   *textField
	links   linksEditor
	value   model.ChannelManage
	checked string
	status  string
	blocked []model.PublicChannel
}

func nameProblem(err error) string {
	switch {
	case err == nil:
		return "available"
	case errors.Is(err, model.ErrUsernameInvalid):
		return "invalid"
	case errors.Is(err, model.ErrUsernameTaken):
		return "taken"
	case errors.Is(err, model.ErrNameForSale):
		return "sale"
	case errors.Is(err, model.ErrPublicLimit):
		return "publicLimit"
	case errors.Is(err, model.ErrPublicDisabled):
		return "publicDisabled"
	}
	return ""
}

func (m *managePage) openType(problem error) *typeEditor {
	v := m.push("type")
	b := m.draft
	e := &typeEditor{manageSection: v, m: m, store: m.store.(model.ChannelNames), field: manageField(b.Username, 32), value: b, checked: b.Username}
	e.links = linksEditor{positions: map[string]*linkMotion{}, links: slices.Clone(b.Names)}
	e.choice = radio.NewRadios([]bool{true, false}, b.PublicName() != "", func(on bool) {
		if !on {
			v.stop()
			e.checked = ""
			e.status = ""
		}
	})
	v.body = e.layout
	v.update = e.edit
	v.apply = e.commit
	v.valid = e.canSave
	if problem != nil {
		e.status = nameProblem(problem)
		e.choice.SetValue(true)
	} else if m.original.PublicName() == "" {
		e.check(".bad.", true)
	} else if b.Username != m.original.Username {
		e.status = "available"
	}
	return e
}

func (e *typeEditor) check(name string, probe bool) {
	m := e.m
	e.stop()
	if !probe {
		e.status = ""
		e.checked = name
		if name == "" || strings.EqualFold(name, m.original.Username) {
			return
		}
		if !model.ValidUsername(name) {
			e.status = "invalid"
			return
		}
	}
	manageJob(m, func(ctx context.Context) ([]model.PublicChannel, error) {
		if !probe {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
		err := e.store.CheckChannelName(ctx, m.id, name)
		if errors.Is(err, model.ErrPublicLimit) {
			list, fetch := e.store.PublicChannels(ctx, m.id)
			if fetch != nil {
				return nil, fetch
			}
			return list, err
		}
		return nil, err
	}, func(list []model.PublicChannel, err error, l localization.Catalog) {
		if !probe && name != e.field.Text() {
			return
		}
		status := nameProblem(err)
		switch status {
		case "publicLimit", "publicDisabled":
			e.choice.SetValue(false)
			e.blocked = list
		case "":
			m.toast(err, l)
		default:
			if probe {
				return
			}
		}
		e.status = status
	})
	e.soft = true
}

func (e *typeEditor) edit(gtx layout.Context, l localization.Catalog) {
	e.field.Submitted(gtx)
	if e.choice.GetValue() && e.field.Text() != e.checked {
		e.check(e.field.Text(), false)
	}
}

func (e *typeEditor) canSave() bool {
	if !e.choice.GetValue() {
		return true
	}
	if e.job != nil || len(e.blocked) > 0 || e.status == "publicDisabled" {
		return false
	}
	n := e.field.Text()
	if n == "" {
		return slices.ContainsFunc(e.links.links, func(n model.Username) bool { return n.Active && n.Collectible })
	}
	return strings.EqualFold(n, e.m.original.Username) || n == e.checked && e.status == "available"
}

func (e *typeEditor) commit() {
	b, m, l := e.value, e.m, e.catalog
	e.stop()
	b.Names = slices.Clone(e.links.links)
	b.Username = e.field.Text()
	if e.choice.GetValue() {
		b.JoinRequest = m.original.JoinRequest
		m.draft = b
		m.back()
		return
	}
	b.Username = ""
	for i := range b.Names {
		b.Names[i].Active = false
	}
	finish := func(all bool) { b.ApplyToInvites = all; m.draft = b; m.back() }
	approve := func() {
		if b.JoinRequest == m.original.JoinRequest {
			finish(false)
			return
		}
		manageJob(m, func(ctx context.Context) (bool, error) { return e.store.HasChannelInvites(ctx, m.id) }, func(has bool, err error, l localization.Catalog) {
			if err != nil {
				m.toast(err, l)
				return
			}
			if !has {
				finish(false)
				return
			}
			m.ask(l.T("manage.allInvites"), l.T("sessions.yes"), func() { finish(true) })
			m.decline = func() { finish(false) }
		})
	}
	if m.draft.PublicName() != "" && slices.ContainsFunc(m.original.Names, func(n model.Username) bool { return n.Active && n.Collectible }) {
		m.ask(l.T("manage.dropNames"), l.T("manage.private"), approve)
	} else {
		approve()
	}
}

func (e *typeEditor) release(c model.PublicChannel) {
	m, l := e.m, e.catalog
	m.ask(l.Format("manage.releaseAsk", map[string]string{"name": c.Username}), l.T("manage.release"), func() {
		manageJob(m, func(ctx context.Context) (bool, error) {
			return true, m.store.SaveChannel(ctx, c.Chat.ID, model.ChannelUsername, model.ChannelManage{})
		}, func(_ bool, err error, l localization.Catalog) {
			if err != nil {
				m.toast(err, l)
				return
			}
			e.blocked = nil
			e.status = ""
			e.checked = ""
			e.choice.SetValue(true)
		})
	})
}

func (e *typeEditor) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	m := e.m
	e.choice.Update(gtx)
	choice := func(gtx layout.Context) layout.Dimensions {
		return e.choice.Layout(gtx, radio.LeadingKind, map[bool]string{true: l.T("manage.public") + " · " + l.T("manage.publicHint"), false: l.T("manage.private") + " · " + l.T("manage.privateHint")})
	}
	var rows []layout.Widget
	if e.choice.GetValue() {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return e.field.Layout(gtx, l.T("manage.publicField")+" · t.me/", e.status != "" && e.status != "available")
			})
		}, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return m.info.layoutNames(gtx, l, &e.links, false) })
		})
	} else {
		if e.value.Permanent != "" {
			rows = append(rows, m.linkRows(gtx, l, e.value.Permanent)...)
		}
		rows = append(rows, e.toggle("approve", l.T("manage.approve"), e.value.JoinRequest, func(on bool) { e.value.JoinRequest = on }))
	}
	if e.status != "" && (e.choice.GetValue() || e.status == "publicLimit" || e.status == "publicDisabled") {
		rows = append(rows, manageHint(l.T("manage."+e.status)))
	}
	for _, ch := range e.blocked {
		rows = append(rows, e.row(ch.Username, iconLink, ch.Chat.Title, "@"+ch.Username, func() { e.release(ch) }))
	}
	return manageColumn(gtx, e.card(0, choice), e.card(1, rows...), e.card(2, e.toggle("protect", l.T("manage.protect"), e.value.NoForwards, func(on bool) { e.value.NoForwards = on }), manageHint(l.T("manage.protectHint"))))
}

func (m *managePage) linkRows(gtx layout.Context, l localization.Catalog, url string) []layout.Widget {
	p, v := m.info, m.top()
	return []layout.Widget{
		v.row("copy", iconCopy, strings.TrimPrefix(url, "https://"), l.T("info.copy_link"), func() { m.copyLink(gtx, l, url) }),
		v.row("share", iconForward, l.T("rich.share"), "", func() { m.shareLink(gtx, url) }),
		v.row("qr", iconQRCode, l.T("info.qr"), "", func() { p.qr.address = url; p.OpenQR() }),
	}
}

func (m *managePage) copyLink(gtx layout.Context, l localization.Catalog, url string) {
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(url))})
	m.info.modal.Toast(l.T("info.link_copied"))
}

func (m *managePage) shareLink(gtx layout.Context, url string) {
	store := m.info.source.(model.Store)
	m.share = forwardPicker{folders: store.Folders, shareURL: url}
	m.share.usernames, _ = store.(model.UsernameSource)
	m.share.presence, _ = store.(model.PresenceSource)
	m.sent = map[int64]int64{}
	m.share.open(gtx)
}

func (m *managePage) layoutShare(gtx layout.Context, l localization.Catalog) {
	f, p := &m.share, m.info
	if told, done := f.result(l); done && told != "" {
		p.modal.Toast(l.T("folder_links.sent"))
	}
	store := p.source.(model.Store)
	rights, _ := store.(model.RightsSource)
	chats := f.recipients(gtx, store.Chats(), rights, l)
	if !f.layout(gtx, l, chats, p.drawAvatar) || f.modal.closing {
		return
	}
	sender, ok := store.(model.ComposerStore)
	if !ok {
		f.modal.Toast(l.T("history.forward_failed"))
		return
	}
	to := f.chosen[0].ID
	if m.sent[to] == 0 {
		m.sent[to] = randomMessageID()
	}
	msg := model.OutgoingMessage{RandomID: m.sent[to], Text: f.shareURL}
	f.send(context.Background(), func(ctx context.Context, to int64) error { return sender.Send(ctx, to, msg) }, p.invalidate)
}
