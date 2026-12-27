// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"gio-mw/wdk"
	"gioui.org/layout"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"time"
)

type managePage struct {
	info            *chatInfo
	store           model.ChannelManager
	id              int64
	stack           []*manageSection
	original, draft model.ChannelManage
	ready, drawing  bool
	revision        uint64
}

type manageSection struct {
	key     string
	scroll  scrollPage
	rows    map[string]*settingsItem
	heights [8]heightTransition
	retry   surface
	job     chan func(localization.Catalog)
	cancel  context.CancelFunc
	problem error
	reload  func()
	update  func(layout.Context, localization.Catalog)
	body    func(layout.Context, localization.Catalog) layout.Dimensions
}

func canManage(store any, id int64, kind model.ChatKind) bool {
	s, ok := store.(model.ChannelManager)
	return ok && kind == model.KindChannel && s.CanManage(id)
}
func (p *chatInfo) canManage() bool {
	return p.own == nil && !p.closed && canManage(p.source, p.chat.ID, p.chat.Kind)
}
func (p *chatInfo) inSection() bool {
	return p.section != "" || p.themePage || p.qr.shown || p.manage != nil
}
func (p *chatInfo) stopManagement() {
	if m := p.manage; m != nil {
		for _, v := range m.stack {
			v.stop()
		}
		p.manage = nil
	}
}
func (p *chatInfo) openManagement() {
	if !p.canManage() {
		return
	}
	p.stopManagement()
	m := &managePage{info: p, store: p.source.(model.ChannelManager), id: p.chat.ID}
	p.manage = m
	v := m.push("title")
	v.body = m.home
	v.reload = m.read
	m.read()
}
func (m *managePage) push(key string) *manageSection {
	v := &manageSection{key: key, rows: map[string]*settingsItem{}}
	m.stack = append(m.stack, v)
	m.info.invalidate()
	return v
}
func (m *managePage) top() *manageSection { return m.stack[len(m.stack)-1] }
func (m *managePage) back() {
	m.top().stop()
	if len(m.stack) == 1 {
		m.info.stopManagement()
	} else {
		m.stack = m.stack[:len(m.stack)-1]
	}
	m.info.invalidate()
}
func (v *manageSection) stop() {
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.job = nil
}

// Each read owns its reply channel. Leaving a page detaches even an answer
// already enqueued. Only the window executes the returned closure.
func manageJob[T any](m *managePage, work func(context.Context) (T, error), take func(T, error, localization.Catalog)) {
	v := m.top()
	v.stop()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	ch := make(chan func(localization.Catalog), 1)
	v.job, v.cancel, v.problem = ch, cancel, nil
	invalidate := m.info.invalidate
	deliver := func(value T, err error) { ch <- func(l localization.Catalog) { take(value, err, l) }; invalidate() }
	go func() {
		defer crash.Recover("channel management", func(e *crash.Panic) { var zero T; deliver(zero, e) })
		defer cancel()
		deliver(work(ctx))
	}()
}
func (m *managePage) read() {
	m.revision = m.store.ManageRevision(m.id)
	manageJob(m, func(ctx context.Context) (model.ChannelManage, error) { return m.store.ChannelManage(ctx, m.id) }, func(data model.ChannelManage, err error, l localization.Catalog) {
		if err != nil {
			m.failed(err, l)
			return
		}
		m.original, m.draft, m.ready = data, data, true
	})
}
func (m *managePage) failed(err error, l localization.Catalog) {
	m.top().problem = err
	m.info.modal.Toast(linksErrorText(err, l))
}
func (m *managePage) update(gtx layout.Context, l localization.Catalog) {
	m.drawing = true
	v := m.top()
	select {
	case done := <-v.job:
		v.stop()
		done(l)
	default:
	}
	if m.info.manage == m && v == m.top() && v.job == nil {
		if v.problem != nil && v.retry.Clicked(gtx) && v.reload != nil {
			v.reload()
		} else if v.update != nil {
			v.update(gtx, l)
		}
	}
	m.drawing = false
}
func (m *managePage) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	m.drawing = true
	d := m.content(gtx, l)
	m.drawing = false
	return d
}
func (m *managePage) content(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	v := m.top()
	if v.job != nil {
		return m.info.loader.page(gtx, l)
	}
	if v.problem != nil {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &v.retry, l.T("manage.retry")) })
	}
	return v.scroll.layout(gtx, func(gtx layout.Context) layout.Dimensions { return v.body(gtx, l) })
}
func manageColumn(gtx layout.Context, ws ...layout.Widget) layout.Dimensions {
	var rows []layout.FlexChild
	for _, w := range ws {
		if w != nil {
			rows = append(rows, layout.Rigid(w))
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}
func (v *manageSection) card(i int, ws ...layout.Widget) layout.Widget {
	if len(ws) == 0 {
		return nil
	}
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return v.heights[i].Card(gtx, func(gtx layout.Context) layout.Dimensions { return manageColumn(gtx, ws...) }, 6)
		})
	}
}
func (v *manageSection) item(key string) *settingsItem {
	if v.rows[key] == nil {
		v.rows[key] = new(settingsItem)
	}
	return v.rows[key]
}
func (v *manageSection) row(key string, icon wdk.IconWidget, title, sub string, action func()) layout.Widget {
	it := v.item(key)
	return func(gtx layout.Context) layout.Dimensions {
		if action == nil {
			gtx = gtx.Disabled()
		} else if it.click.Clicked(gtx) {
			action()
		}
		return it.Layout(gtx, icon, title, sub)
	}
}
func (m *managePage) home(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	p, v := m.info, m.top()
	var actions []layout.Widget
	var remove layout.Widget
	if s, ok := p.source.(model.AdminLogStore); ok && s.AdminLogAvailable(m.id) && p.manageOpen != nil {
		actions = append(actions, v.row("recent", iconJournal, l.T("manage.recent"), "", func() { c := p.chat; p.Close(); p.manageOpen(c, true) }))
	}
	if m.draft.Creator && p.manageDelete != nil {
		remove = v.card(3, v.row("delete", iconDelete, l.T("manage.delete"), "", func() { c := p.chat; p.Close(); p.manageDelete(c) }))
	}
	return manageColumn(gtx, v.card(2, actions...), remove)
}
