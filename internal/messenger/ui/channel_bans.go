// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"gio-mw/token"
	"gio-mw/widget/indicator"
	"gioui.org/layout"
	"gioui.org/op"

	"github.com/gotd/td/tgerr"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

// Keep the people in selection order, including those outside the current
// search. The avatar and its check are the same as in the forward picker.
type banPicker struct {
	unblock bool
	list    chatPickerList
	picked  []model.ChannelPerson
	next    surface
}

func (b *banPicker) clear() {
	b.list.selection, b.picked = make(map[int64]bool), nil
}

func (b *banPicker) toggle(a model.ChannelPerson) {
	id := a.Chat.ID
	if b.list.selection[id] {
		delete(b.list.selection, id)
		b.picked = slices.DeleteFunc(b.picked, func(other model.ChannelPerson) bool { return other.Chat.ID == id })
		return
	}
	b.list.selection[id] = true
	b.picked = append(b.picked, a)
}

func (b *banPicker) canPick(c model.ChannelManage, a model.ChannelPerson) bool {
	if b.unblock {
		return c.Allows(a, model.UnbanSubscriber)
	}
	return a.Member && !a.Banned && c.Can(model.AdminBlock) && c.Editable(a) && (!a.Admin || c.Can(model.AdminGrant))
}

func (b *banPicker) row(gtx layout.Context, m *managePage, a model.ChannelPerson, detail string, l localization.Catalog) layout.Dimensions {
	id := a.Chat.ID
	locked := !b.canPick(m.draft, a)
	if r := b.list.rows[id]; r != nil && r.Clicked(gtx) && !locked {
		b.toggle(a)
	}
	return b.list.row(gtx, a.Chat, l.ChatTitle(a.Chat), detail, m.info.drawAvatar, b.list.selection[id], locked)
}

func (p *peoplePage) banAction(l localization.Catalog) string {
	if p.kind == model.Blacklist && p.m.draft.Group() {
		return l.T("blocked.unblock")
	}
	return l.T("manage.kick")
}

func (p *peoplePage) confirmBans(l localization.Catalog) {
	m := p.m
	people := slices.Clone(p.bans.picked)
	if len(people) == 0 {
		return
	}
	key := "removeAsk"
	if m.original.Kind == model.BasicGroup {
		key = "basicRemoveAsk"
	}
	if p.bans.unblock {
		key = "unbanAskMany"
	}
	text := m.format(l, key, map[string]string{"count": settingrules.GroupDigits(len(people))})
	var admins []string
	for _, a := range people {
		if !p.bans.canPick(m.draft, a) {
			m.info.modal.Toast(l.T("manage.readonly"))
			return
		}
		if a.Admin {
			admins = append(admins, l.ChatTitle(a.Chat))
		}
	}
	if len(admins) > 2 {
		text += "\n" + l.Format("manage.banAdminCount", map[string]string{"count": settingrules.GroupDigits(len(admins))})
	} else if len(admins) > 0 {
		text += "\n" + m.format(l, "removeAdmins", map[string]string{"names": strings.Join(admins, ", ")})
	}
	m.ask(text, p.banAction(l), func() { p.startBans(people) })
}

const banPause = 200 * time.Millisecond

type banProgress struct {
	total, succeeded, failed int
	restricted               int
	completed, demoted       []int64
	current                  string
	until                    time.Time
	firstErr                 error
	done, canceled           bool
}

// Every attempt is paced, including a retry or the ban after a demotion.
// Only an explicit FLOOD_WAIT retries the same operation. An ambiguous
// transport error must not replay a possibly successful change.
func runBans(ctx context.Context, store model.ChannelPeople, id int64, people []model.ChannelPerson, unblock bool, report func(banProgress)) {
	state := banProgress{total: len(people), completed: make([]int64, 0, len(people))}
	defer func() {
		state.done = true
		state.canceled = ctx.Err() != nil && state.succeeded+state.failed < state.total
		report(state)
	}()
	defer crash.Recover("channel ban queue", func(e *crash.Panic) {
		state.firstErr = e
		state.failed = state.total - state.succeeded
	})
	var next time.Time
	change := func(a model.ChannelPerson, action model.PersonAction) error {
		for {
			if delay := time.Until(next); delay > 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(delay):
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			state.until = time.Time{}
			report(state)
			attempt, cancel := context.WithTimeout(ctx, 90*time.Second)
			err := store.ChangePerson(attempt, id, a, action, 0)
			cancel()
			next = time.Now().Add(banPause)
			wait, flood := tgerr.AsFloodWait(err)
			if !flood {
				return err
			}
			next = time.Now().Add(max(wait, banPause))
			state.until = next
			report(state)
		}
	}
	for _, a := range people {
		if ctx.Err() != nil {
			return
		}
		state.current = a.Chat.Title
		report(state)
		var err error
		if unblock {
			err = change(a, model.UnbanSubscriber)
		} else if a.Admin {
			err = change(a, model.RemoveAdmin)
			if err == nil {
				state.demoted = append(state.demoted, a.Chat.ID)
				a.Admin = false
			}
		}
		if !unblock && err == nil {
			err = change(a, model.BanSubscriber)
		}
		if err == nil {
			state.succeeded++
			if a.Restricted && !unblock {
				state.restricted++
			}
			state.completed = append(state.completed, a.Chat.ID)
		} else if ctx.Err() != nil {
			return
		} else {
			state.failed++
			if state.firstErr == nil {
				state.firstErr = err
			}
		}
		report(state)
	}
}

type banDialog struct {
	page     *peoplePage
	modal    modal
	bar      *indicator.Indicator
	cancel   surface
	stop     context.CancelFunc
	stopping bool
	progress atomic.Pointer[banProgress]
}

func (p *peoplePage) newBanDialog(total int, stop context.CancelFunc) *banDialog {
	d := &banDialog{page: p, bar: indicator.Linear(), stop: stop}
	d.progress.Store(&banProgress{total: total})
	d.modal.Open()
	return d
}

func (p *peoplePage) startBans(people []model.ChannelPerson) {
	m := p.m
	if m.batch != nil || len(people) == 0 {
		return
	}
	p.stop()
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	d := p.newBanDialog(len(people), cancel)
	m.batch = d
	store, id, invalidate, unblock := p.store, m.id, m.info.invalidate, p.bans.unblock
	report := func(state banProgress) { d.progress.Store(&state); invalidate() }
	go func() {
		defer crash.Recover("channel bans", nil)
		defer cancel()
		runBans(ctx, store, id, people, unblock, report)
	}()
}

func (m *managePage) updateBans(gtx layout.Context, l localization.Catalog) {
	d := m.batch
	d.modal.Update(gtx, true)
	if d.cancel.Clicked(gtx) && !d.stopping {
		d.stopping = true
		d.stop()
	}
	state := d.progress.Load()
	if !state.done {
		return
	}
	m.batch = nil
	b := &m.draft
	if d.page.bans.unblock {
		b.Kicked = max(0, b.Kicked-state.succeeded)
	} else {
		b.Members = max(0, b.Members-state.succeeded)
		if b.Kind != model.BasicGroup {
			b.Kicked += state.succeeded
		}
		b.Restricted = max(0, b.Restricted-state.restricted)
		m.original.Restricted = b.Restricted
		b.Admins = max(0, b.Admins-len(state.demoted))
	}
	m.original.Members, m.original.Kicked, m.original.Admins = b.Members, b.Kicked, b.Admins
	prefix := "ban"
	if d.page.bans.unblock {
		prefix = "unban"
	}
	key := prefix + "Result"
	if state.canceled {
		key = prefix + "Canceled"
	}
	message := m.format(l, key, map[string]string{"removed": settingrules.GroupDigits(state.succeeded), "total": settingrules.GroupDigits(state.total)})
	if state.failed != 0 {
		message += ". " + m.format(l, prefix+"Errors", map[string]string{"count": settingrules.GroupDigits(state.failed)}) + ". " + m.errorText(state.firstErr, l)
	}
	m.info.modal.Toast(message)
	// One dismissed whom the queue did not get to remove is a subscriber.
	d.page.dismissed(state.demoted...)
	d.page.removePeople(state.completed)
}

// dismissed shows those of ids as what they are now, no administrators.
func (p *peoplePage) dismissed(ids ...int64) {
	// Dismissal is already final if the next restriction fails and the
	// editor is closed without a retry.
	if p.kind == model.Administrators && p.m.draft.Group() {
		p.removePeople(ids)
		return
	}
	lists := [][]model.ChannelPerson{p.people}
	if p.bans != nil {
		lists = append(lists, p.bans.picked)
	}
	for _, list := range lists {
		for i, a := range list {
			if slices.Contains(ids, a.Chat.ID) {
				list[i].Admin, list[i].Rights, list[i].By = false, 0, ""
				if p.m.draft.Group() {
					list[i].Rank = ""
				}
			}
		}
	}
}

// removePeople takes those removed off the page loaded, once. It keeps the
// first visible person in place when earlier rows disappear, and any
// selection not processed.
func (p *peoplePage) removePeople(ids []int64) {
	if len(ids) == 0 {
		return
	}
	removed := make(map[int64]bool, len(ids))
	for _, id := range ids {
		removed[id] = true
		if p.bans != nil {
			delete(p.bans.list.selection, id)
		}
	}
	gone := func(a model.ChannelPerson) bool { return removed[a.Chat.ID] }
	if p.bans != nil {
		p.bans.picked = slices.DeleteFunc(p.bans.picked, gone)
	}
	pos := &p.scroll.list.Position
	first := pos.First
	for _, a := range p.people[:min(first, len(p.people))] {
		if gone(a) {
			pos.First--
		}
	}
	n := len(p.people)
	p.people = slices.DeleteFunc(p.people, gone)
	p.offset = max(0, p.offset-(n-len(p.people)))
	if pos.First >= len(p.people) {
		pos.First = max(0, len(p.people)-1)
		pos.Offset = 0
	}
}

func (d *banDialog) layout(gtx layout.Context, l localization.Catalog) {
	s := d.progress.Load()
	title := d.page.m.text(l, "removing")
	if d.page.bans.unblock {
		title = d.page.m.text(l, "unblocking")
	}
	done := s.succeeded + s.failed
	status := l.Format("manage.banProgress", map[string]string{"done": settingrules.GroupDigits(done), "total": settingrules.GroupDigits(s.total)})
	detail := s.current
	if wait := time.Until(s.until); wait > 0 {
		detail = l.Format("manage.banWait", map[string]string{"time": waitText(wait, l)})
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)})
	}
	if d.stopping {
		detail = l.T("manage.banStopping")
	}
	d.modal.Layout(gtx, true, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			rows := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, title, token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
				}), vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, detail, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 2)
				}), vspace(12),
			}
			rows = append(rows, progressRows(d.bar, status, float32(done)/float32(s.total))...)
			rows = append(rows, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if d.stopping {
					gtx = gtx.Disabled()
				}
				return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return textButton(gtx, &d.cancel, l.T("page.cancel"))
				})
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
		}, defaultCardPadding)
	})
}
