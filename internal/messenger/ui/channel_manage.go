// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"strings"
	"time"

	"gio-mw/wdk"
	"gio-mw/widget/button"
	"gio-mw/widget/toggle"
	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type managePage struct {
	communityToast  func(string)
	openPack        func() *groupStickerEditor
	welcome         welcomeRead
	pendingCopy     string
	pendingShare    string
	menu            manageMenu
	batch           *banDialog
	share           linkShare
	info            *chatInfo
	store           model.ChannelManager
	id              int64
	stack           []*manageSection
	original, draft model.ChannelManage
	ready, drawing  bool
	revision        uint64
	title, about    *textField
	// titleRead and aboutRead are the fields' texts as they were filled in,
	// which a field may keep otherwise than Telegram has them.
	titleRead, aboutRead  string
	saving, awaitingGroup bool
	question              modal
	yes, no, stay         surface
	prompt, positive      string
	accept, decline       func()
}

type manageSection struct {
	dispose  func()
	listBody bool
	soft     bool
	// writing: the job changes the channel. It is waited for: its answer may
	// be all that tells whether Telegram made the change.
	writing            bool
	catalog            localization.Catalog
	key                string
	toggles            map[string]*toggle.Toggle[string]
	save, cancelButton *button.Button
	apply              func()
	valid              func() bool
	action             string
	scroll             scrollPage
	rows               map[string]*settingsItem
	heights            [8]heightTransition
	retry              surface
	job                chan func(localization.Catalog)
	cancel             context.CancelFunc
	problem            error
	reload             func()
	update             func(layout.Context, localization.Catalog)
	body               func(layout.Context, localization.Catalog) layout.Dimensions
}

func canManage(store any, id int64, kind model.ChatKind) bool {
	s, ok := store.(model.ChannelManager)
	if !ok || kind != model.KindChannel && kind != model.KindGroup {
		return false
	}
	actual, allowed := s.ManageKind(id)
	return allowed && kind == actual
}

// manageText also works before the full peer arrives, in the menu and header.
func manageText(l localization.Catalog, kind model.ChatKind, key string) string {
	return l.T(manageKey(l, kind, key))
}

func manageKey(l localization.Catalog, kind model.ChatKind, key string) string {
	if strings.HasPrefix(key, "community.") {
		return key
	}
	if kind == model.KindGroup {
		name := "manage_group." + key
		if l.T(name) != name {
			return name
		}
	}
	return "manage." + key
}

func (m *managePage) format(l localization.Catalog, key string, args map[string]string) string {
	return l.Format(manageKey(l, m.info.chat.Kind, key), args)
}

func (m *managePage) text(l localization.Catalog, key string) string {
	return manageText(l, m.info.chat.Kind, key)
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
			if v.dispose != nil {
				v.dispose()
			}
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
	v.apply = m.save
	v.valid = m.valid
	v.update = m.edit
	v.reload = m.read
	m.read()
}

func newManageSection(key string) *manageSection {
	return &manageSection{key: key, save: button.Filled(), cancelButton: button.Text(), toggles: map[string]*toggle.Toggle[string]{}, rows: map[string]*settingsItem{}}
}

func (m *managePage) push(key string) *manageSection {
	v := newManageSection(key)
	m.stack = append(m.stack, v)
	m.info.invalidate()
	return v
}

func (m *managePage) top() *manageSection { return m.stack[len(m.stack)-1] }

// busy tells whether a change is on its way to Telegram.
func (m *managePage) busy() bool { return m.saving || m.top().writing }

func (m *managePage) back() {
	if m.busy() {
		return
	}
	if len(m.stack) == 1 && m.info.chat.Kind == model.KindCommunity {
		m.info.Close()
		return
	}
	if len(m.stack) == 1 && m.dirty() {
		m.leave(m.info.stopManagement)
		return
	}
	m.top().stop()
	if m.top().dispose != nil {
		m.top().dispose()
	}
	if len(m.stack) == 1 {
		m.info.stopManagement()
	} else {
		m.stack = m.stack[:len(m.stack)-1]
		// Leaving a failed post-conversion read cannot expose an editor
		// backed by the obsolete basic group rights.
		if m.awaitingGroup {
			m.adoptGroup(m.id, nil)
		}
	}
	m.info.invalidate()
}

func (v *manageSection) stop() {
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.job = nil
	v.soft, v.writing = false, false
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

// manageWrite is manageJob for a change of the channel: the page and the
// dialog stay until its answer comes.
func manageWrite(m *managePage, work func(context.Context) error, take func(error, localization.Catalog)) {
	v := m.top()
	manageJob(m, func(ctx context.Context) (struct{}, error) { return struct{}{}, work(ctx) }, func(_ struct{}, err error, l localization.Catalog) { take(err, l) })
	v.writing = true
}

// read asks for the channel, the first time and as it changes. The page read
// before stays while it is read again, and keeps what was typed meanwhile.
func (m *managePage) read() {
	m.revision = m.store.ManageRevision(m.id)
	again := m.ready
	manageJob(m, func(ctx context.Context) (model.ChannelManage, error) { return m.store.ChannelManage(ctx, m.id) }, func(data model.ChannelManage, err error, l localization.Catalog) {
		if s, ok := m.store.(model.GroupMigration); ok {
			if to := s.MigratedGroup(m.id); to != 0 {
				if again {
					m.takeFields()
				}
				m.adoptGroup(to, nil)
				return
			}
		}
		if again && err != nil {
			return
		}
		if err != nil {
			m.failed(err, l)
			return
		}
		if again {
			// Taken before edit looks at the fields, which may differ by now.
			m.takeFields()
			if m.dirty() {
				m.revision = ^uint64(0)
				return
			}
			m.original, m.draft = data, data
			m.fillFields()
			return
		}
		m.original, m.draft = data, data
		m.initFields()
		if s, ok := m.store.(model.CommunityManager); ok && data.CanLinkCommunity() {
			if linked := s.LinkedCommunity(m.id); linked != 0 && s.Community(linked).Title == "" {
				s.OpenCommunity(linked)
			}
		}
		if open := m.openPack; open != nil {
			m.openPack = nil
			open()
		}
	})
	m.top().soft = again
}

func (m *managePage) initFields() {
	m.ready = true
	m.title, m.about = manageField("", 128), manageField("", 255)
	// Before its text: a field of one line has no line breaks.
	m.about.editor.SingleLine = false
	m.about.editor.Submit = false
	m.fillFields()
}

// fillFields shows the title and the description of the channel as read.
func (m *managePage) fillFields() {
	setManageField(m.title, m.original.Title)
	setManageField(m.about, m.original.About)
	m.titleRead, m.aboutRead = m.title.Text(), m.about.Text()
}

// setManageField leaves a field that has text already as it is, with its
// caret.
func setManageField(f *textField, text string) {
	if f.Text() != text {
		f.editor.SetText(text)
	}
}

func (m *managePage) failed(err error, l localization.Catalog) {
	m.top().problem = err
	m.toast(err, l)
}

func (m *managePage) update(gtx layout.Context, l localization.Catalog) {
	m.drawing = true
	v := m.top()
	v.catalog = l
	if m.pendingCopy != "" {
		m.copyLink(gtx, l, m.pendingCopy)
		m.pendingCopy = ""
	}
	if m.pendingShare != "" {
		m.shareLink(gtx, m.pendingShare)
		m.pendingShare = ""
	}
	select {
	case done := <-v.job:
		v.stop()
		done(l)
	default:
	}
	if m.info.manage == m && v == m.top() && (v.job == nil || v.soft) {
		if v.problem != nil && v.retry.Clicked(gtx) && v.reload != nil {
			v.reload()
		} else if v.problem == nil {
			if v.update != nil {
				v.update(gtx, l)
			}
			if m.info.manage == m && v == m.top() && (v.job == nil || v.soft) && v.apply != nil {
				if v.cancelButton.Clicked(gtx) {
					m.back()
				} else if v.save.Clicked(gtx) && (v.valid == nil || v.valid()) {
					v.apply()
				}
			}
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
	if v.job != nil && !v.soft {
		return m.info.loader.page(gtx, l)
	}
	if v.problem != nil {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &v.retry, l.T("manage.retry")) })
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		if v.listBody {
			return v.body(gtx, l)
		}
		return v.scroll.layout(gtx, func(gtx layout.Context) layout.Dimensions { return v.body(gtx, l) })
	}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if v.apply == nil {
				return layout.Dimensions{}
			}
			if v.valid != nil && !v.valid() {
				v.save.Disable()
			} else {
				v.save.Enable()
			}
			key := v.action
			if key == "" {
				key = "page.save"
			}
			return layout.UniformInset(8).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return buttonRow(gtx, func(gtx layout.Context) layout.Dimensions { return v.cancelButton.Layout(gtx, l.T("page.cancel")) }, func(gtx layout.Context) layout.Dimensions { return v.save.Layout(gtx, l.T(key)) })
			})
		}))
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
	it.alignValue = true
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
	actions := m.peopleRows(l)
	if store, ok := m.store.(model.WelcomeMessagesStore); ok && m.draft.Can(model.AdminWelcome) && p.manageWelcome != nil {
		m.welcome.sync(store, m.id, p.invalidate)
		actions = append([]layout.Widget{v.row("welcome", iconMessages, l.T("manage.welcome"), m.welcome.preview(l), func() {
			m.leave(func() {
				c := p.chat
				p.Close()
				p.manageWelcome(c, m.welcome)
			})
		})}, actions...)
	}
	if m.draft.Can(model.AdminInfo) {
		actions = append([]layout.Widget{m.reactionRow(l)}, actions...)
	}
	var remove layout.Widget
	if s, ok := p.source.(model.AdminLogStore); ok && m.draft.Kind != model.BasicGroup && (!m.draft.Group() || m.draft.Admin || m.draft.Creator) && s.AdminLogAvailable(m.id) && p.manageOpen != nil {
		actions = append(actions, v.row("recent", iconJournal, l.T("manage.recent"), "", func() { m.leave(func() { c := p.chat; p.Close(); p.manageOpen(c, true) }) }))
	}
	if m.draft.Creator && p.manageDelete != nil {
		remove = v.card(3, v.row("delete", iconDelete, m.text(l, "delete"), "", func() { m.leave(func() { c := p.chat; p.Close(); p.manageDelete(c) }) }))
	}
	var fields layout.Widget
	var settings []layout.Widget
	if m.draft.Creator {
		key := "public"
		if m.draft.PublicName() == "" {
			key = "private"
			if m.draft.NoForwards {
				key = "restricted"
			}
		}
		settings = append(settings, v.row("type", iconSettings, m.text(l, "type"), m.text(l, key), func() { m.openType(nil) }))
	}
	if m.draft.Discussion.Chat.ID != 0 || !m.draft.Group() && m.draft.Can(model.AdminInfo) {
		name := m.draft.Discussion.Chat.Title
		if name == "" {
			name = m.text(l, "addGroup")
		}
		settings = append(settings, v.row("discussion", iconDiscussion, m.text(l, "discussion"), name, m.discussion))
	}
	if m.draft.EditorRules().CanEdit(model.ChannelHistory) {
		settings = append(settings, v.row("historyVisibility", iconHistory, m.text(l, "historyRow"), m.historyLabel(l, m.draft.HiddenHistory), m.historyVisibility))
	}
	if m.draft.EditorRules().ShowsForum() {
		settings = append(settings, m.forumRows(l)...)
	}
	if m.draft.CanEditInfo() {
		fields = m.fields(l)
	}
	if m.draft.CanEdit(model.ChannelDirect) {
		settings = append(settings, m.directRow(l))
	}
	if _, ok := m.store.(model.ChannelLook); ok && m.draft.CanEditLook() {
		settings = append(settings, v.row("look", iconPalette, l.T("manage.look"), "", func() { m.look() }))
	}
	if m.draft.CanEdit(model.ChannelDirect) {
		settings = append(settings, m.options(l)...)
	}
	var stickers layout.Widget
	if m.canSetStickers() {
		stickers = v.card(4, func(gtx layout.Context) layout.Dimensions { return layoutHeading(gtx, m.text(l, "groupStickers")) },
			v.row("stickerSet", iconEditSticker, m.text(l, "chooseStickers"), m.draft.Stickers.Title, func() { m.groupStickers() }),
			manageHint(m.text(l, "stickerHint")))
	}
	return manageColumn(gtx, fields, v.card(1, settings...), v.card(2, actions...), stickers, m.communityCard(l), remove)
}
