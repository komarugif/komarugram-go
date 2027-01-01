// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"image"
	"slices"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/checkbox"
	"gio-mw/widget/scroll"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// moderationTimeout bounds the whole of it: a sender's messages are deleted a
// part at a time.
const moderationTimeout = 10 * time.Minute

// messageModeration is what the dialog that deletes messages offers an admin
// of a supergroup about their senders, as Telegram Desktop's
// CreateModerateMessagesBox: to report them, to delete all of theirs, to ban
// or restrict them.
type messageModeration struct {
	store   model.MessageModerator
	rights  model.Moderation
	chat    int64
	senders []*moderatedSender
	stop    context.CancelFunc
	loads   chan func()

	report, messages, reactions, restrict *moderationOption
	// all is the box over messages and reactions, for a single sender.
	all     *checkbox.Checkboxes[string]
	allOpen bool
	allMore surface

	// permissions are what the senders may still do: partial, they are
	// restricted by them; otherwise banned.
	permissions permissionSwitches
	partial     bool
	switchKind  surface
	list        scroll.List
	// done are the steps Telegram took, which a retry does not repeat, and
	// given the bans and restrictions among them.
	done  map[string]bool
	given []restrictionGiven
}

type moderatedSender struct {
	chat model.Chat
	// message is one of the sender's, for Telegram to give the sender by.
	message  model.Message
	ids      []model.MessageID
	person   *model.ChannelPerson
	count    int
	hasCount bool
}

// moderationOption is a box for all the senders and, for several, one for each.
type moderationOption struct {
	box    *checkbox.Checkboxes[string]
	people *checkbox.Checkboxes[int64]
	ids    []int64
	open   bool
	more   surface
}

func newModerationOption(ids []int64) *moderationOption {
	o := &moderationOption{ids: ids}
	o.box = checkbox.NewCheckboxes([]string{"all"}, nil, func(values []string) { o.set(len(values) > 0) })
	o.people = checkbox.NewCheckboxes(ids, nil, func([]int64) { o.sync() })
	return o
}

func (o *moderationOption) set(on bool) {
	if on {
		o.people.SetValues(slices.Clone(o.ids))
	} else {
		o.people.SetValues(nil)
	}
	o.sync()
}

func (o *moderationOption) sync() {
	if len(o.people.GetValues()) == len(o.ids) {
		o.box.SetValues([]string{"all"})
	} else {
		o.box.SetValues(nil)
	}
}

func (o *moderationOption) update(gtx layout.Context) {
	o.box.Update(gtx)
	o.people.Update(gtx)
	if o.more.Clicked(gtx) {
		o.open = !o.open
	}
}

func (o *moderationOption) picked(id int64) bool { return slices.Contains(o.people.GetValues(), id) }
func (o *moderationOption) any() bool            { return len(o.people.GetValues()) > 0 }

// moderate is what may be done about the senders of parts; nil for nothing.
func (p *chatPage) moderate(parts []model.Message, rights model.MessageRights) *messageModeration {
	store, ok := p.source.(model.MessageModerator)
	if !ok || !rights.Everyone || p.secret != nil || p.queue != nil || p.templates != nil {
		return nil
	}
	allowed := store.Moderation(p.chat, parts)
	if !allowed.Offered() {
		return nil
	}
	d := &messageModeration{store: store, rights: allowed, chat: p.chat, done: map[string]bool{}}
	var ids []int64
	for _, c := range allowed.Senders {
		s := &moderatedSender{chat: c}
		for _, m := range parts {
			if m.SenderID == c.ID {
				s.message, s.ids = m, append(s.ids, m.Key.MessageID)
			}
		}
		d.senders, ids = append(d.senders, s), append(ids, c.ID)
	}
	d.report, d.messages = newModerationOption(ids), newModerationOption(ids)
	d.reactions, d.restrict = newModerationOption(ids), newModerationOption(ids)
	d.all = checkbox.NewCheckboxes([]string{"all"}, nil, func(values []string) {
		d.messages.set(len(values) > 0)
		d.reactions.set(len(values) > 0)
	})
	d.permissions = permissionSwitches{
		manageSection: newManageSection("moderation"), rules: allowed.Group, personal: true,
		tell:    p.deletion.modal.Toast,
		changed: func() { d.restrict.set(true) },
	}
	d.load(p.invalidate)
	return d
}

func (d *messageModeration) single() bool { return len(d.senders) == 1 }

// load asks how many messages the senders have and, of a single one, what
// they may do now. Without the answers the dialog works all the same.
func (d *messageModeration) load(invalidate func()) {
	ctx, cancel := context.WithTimeout(context.Background(), moderationTimeout)
	d.stop = cancel
	loads := make(chan func(), 2*len(d.senders))
	d.loads = loads
	store, chat, senders, single := d.store, d.chat, slices.Clone(d.senders), d.single()
	count := d.rights.DeleteAll
	go func() {
		defer crash.Recover("senders of messages", nil)
		defer cancel()
		for _, s := range senders {
			person, err := store.ModeratedSender(ctx, s.message)
			if err != nil {
				continue
			}
			if single {
				loads <- func() { d.known(s, person) }
				invalidate()
			}
			if !count {
				continue
			}
			if n, err := store.MessagesFrom(ctx, chat, s.chat.ID); err == nil {
				loads <- func() { s.count, s.hasCount = n, true }
				invalidate()
			}
		}
	}()
}

// known shows what the only sender may do now, unless the user changed it.
func (d *messageModeration) known(s *moderatedSender, person model.ChannelPerson) {
	s.person = &person
	if d.locked() {
		d.restrict.set(false)
		d.restrict.box.Disable()
		d.partial = false
	}
	if !d.restrict.any() {
		d.permissions.value = person.Restrictions
	}
}

// locked tells that the only sender cannot be restricted: an admin of
// another's, or one banned already.
func (d *messageModeration) locked() bool {
	a := d.senders[0].person
	return d.single() && a != nil && (a.Banned || !d.rights.Group.CanRestrictSender(*a))
}

func (d *messageModeration) close() {
	if d != nil && d.stop != nil {
		d.stop()
	}
}

// any tells whether more is to be done than to delete the messages.
func (d *messageModeration) any() bool {
	return d.report.any() || d.messages.any() || d.reactions.any() || d.restrict.any()
}

func (d *messageModeration) update(gtx layout.Context) {
	for {
		select {
		case apply := <-d.loads:
			apply()
			continue
		default:
		}
		break
	}
	d.all.Update(gtx)
	for _, o := range []*moderationOption{d.report, d.messages, d.reactions, d.restrict} {
		o.update(gtx)
	}
	if d.messages.any() && d.reactions.any() {
		d.all.SetValues([]string{"all"})
	} else {
		d.all.SetValues(nil)
	}
	if d.allMore.Clicked(gtx) {
		d.allOpen = !d.allOpen
	}
	if d.switchKind.Clicked(gtx) {
		d.partial = !d.partial
		if d.partial {
			// What opens is at the end: past it, the list stops there.
			d.list.Position.First, d.list.Position.Offset = 0, 1<<20
			d.list.Position.BeforeEnd = true
		}
	}
	d.permissions.update(gtx)
}

// total is how many messages go, as far as it is known.
func (d *messageModeration) total(selected int) int {
	for _, s := range d.senders {
		if s.hasCount && d.messages.picked(s.chat.ID) {
			selected += max(0, s.count-len(s.ids))
		}
	}
	return selected
}

// moderationStep is a request about a sender, by a name of its own.
type moderationStep struct {
	name string
	do   func(context.Context) error
}

// steps are what was chosen, around remove, which deletes the messages. They
// are reported while Telegram has them, and a sender is stopped before their
// messages go.
func (d *messageModeration) steps(remove func(context.Context) error) []moderationStep {
	var before, after []moderationStep
	store, chat := d.store, d.chat
	restrictions := model.GroupRestrictions{Flags: model.RestrictView}
	if d.partial {
		restrictions = d.permissions.value
	}
	single := d.single()
	add := func(to *[]moderationStep, o *moderationOption, name string, id int64, do func(context.Context) error) {
		if o.picked(id) {
			*to = append(*to, moderationStep{fmt.Sprintf("%s/%d", name, id), do})
		}
	}
	for _, s := range d.senders {
		id, message, ids := s.chat.ID, s.message, s.ids
		add(&before, d.report, "report", id, func(ctx context.Context) error { return store.ReportSender(ctx, chat, id, ids) })
		add(&before, d.restrict, "restrict", id, func(ctx context.Context) error {
			person, err := store.ModeratedSender(ctx, message)
			if err != nil {
				return err
			}
			next := restrictions
			if next.Flags&model.RestrictView == 0 && !single {
				// The switches show no one's own restrictions: none is lifted.
				next.Flags |= person.Restrictions.Flags
				next.Until = person.Restrictions.Until
			}
			if next == person.Restrictions {
				return nil
			}
			if err := store.RestrictSender(ctx, chat, person, next); err != nil {
				return err
			}
			d.given = append(d.given, restrictionGiven{person: person, applied: next})
			return nil
		})
		add(&after, d.reactions, "reactions", id, func(ctx context.Context) error { return store.DeleteReactionsFrom(ctx, chat, id) })
		add(&after, d.messages, "messages", id, func(ctx context.Context) error { return store.DeleteMessagesFrom(ctx, chat, id) })
	}
	return slices.Concat(before, []moderationStep{{"delete", remove}}, after)
}

// run takes the steps. One that failed ends it, and the next run goes on from
// there.
func (d *messageModeration) run(ctx context.Context, steps []moderationStep) error {
	for _, s := range steps {
		if d.done[s.name] {
			continue
		}
		if err := s.do(ctx); err != nil {
			return err
		}
		d.done[s.name] = true
	}
	return nil
}

func (p *chatPage) moderationDialog(gtx layout.Context, l localization.Catalog) {
	d, m := &p.deletion, p.deletion.moderation
	if d.busy || d.modal.closing {
		// The boxes want it before every layout of theirs.
		m.update(gtx.Disabled())
	} else {
		m.update(gtx)
		if d.cancel.Clicked(gtx) {
			d.modal.Close()
		}
		if d.all.Clicked(gtx) {
			p.deleteSelected(true, l)
		}
	}
	if !m.any() {
		// Enter only deletes: what else was chosen takes a click.
		d.modal.confirms(&d.all.click)
	}
	sc := scheme(gtx)
	d.modal.Layout(gtx, d.busy, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(440))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			title := l.T("moderate.title_one")
			if n := m.total(len(d.ids)); n != 1 {
				title = l.Count("moderate.title", n, nil)
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, title, token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
				}),
				vspace(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					if d.busy {
						gtx = gtx.Disabled()
					}
					m.list.Axis = layout.Vertical
					return m.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
						return manageColumn(gtx, m.rows(l)...)
					})
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if d.busy {
						return d.loader.centered(gtx, l, 24)
					}
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{Spacing: layout.SpaceStart, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return textButton(gtx, &d.cancel, l.T("history.cancel"))
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return textButtonColor(gtx, &d.all, l.T("delete.confirm"), sc.Error.Color)
						}))
				}))
		}, defaultCardPadding)
	})
}

func (m *messageModeration) rows(l localization.Catalog) []layout.Widget {
	rows := m.option(m.report, l.T("moderate.report"), l, 0)
	if m.rights.DeleteAll && m.single() {
		name := l.ChatTitle(m.senders[0].chat)
		n := 0
		for _, o := range []*moderationOption{m.messages, m.reactions} {
			if o.any() {
				n++
			}
		}
		title := l.Format("moderate.all_from", map[string]string{"user": name})
		rows = append(rows, withExpander(moderationBox(m.all, title), &m.allMore, permissionFraction(n, 2), title, m.allOpen, l))
		if m.allOpen {
			rows = append(rows, m.option(m.messages, l.T("moderate.messages"), l, 28)...)
			rows = append(rows, m.option(m.reactions, l.T("moderate.reactions"), l, 28)...)
		}
	} else if m.rights.DeleteAll {
		rows = append(rows, m.option(m.messages, l.T("moderate.messages"), l, 0)...)
		rows = append(rows, m.option(m.reactions, l.T("moderate.reactions"), l, 0)...)
	}
	if !m.rights.Restrict {
		return rows
	}
	one := m.single()
	title := l.Count("moderate.restrict", len(m.senders), nil)
	switch {
	case !m.partial && one:
		title = l.Format("moderate.ban", map[string]string{"user": l.ChatTitle(m.senders[0].chat)})
	case !m.partial:
		title = l.T("moderate.ban_many")
	}
	if m.locked() {
		why := l.T("moderate.locked")
		if m.senders[0].person.Banned {
			why = l.T("moderate.banned")
		}
		return append(rows, moderationBox(m.restrict.box, title), manageHint(why))
	}
	rows = append(rows, m.option(m.restrict, title, l, 0)...)
	if a := m.senders[0].person; one && a != nil && a.Admin && m.restrict.any() {
		rows = append(rows, manageHint(l.T("manage.banAdmin")))
	}
	if m.rights.Group.Gigagroup {
		return rows
	}
	if m.partial {
		heading := l.T("moderate.permissions_one")
		if !one {
			heading = l.Count("moderate.permissions", len(m.senders), nil)
		}
		rows = append(rows, func(gtx layout.Context) layout.Dimensions { return layoutHeading(gtx, heading) }, m.permissions.controls(l))
	}
	kind := "moderate.partly"
	if m.partial {
		kind = "moderate.fully"
	}
	text := l.Count(kind, len(m.senders), nil)
	return append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return expander(gtx, &m.switchKind, text, text, m.partial, scheme(gtx).Primary.Color)
		})
	})
}

// option is the box of o and, for several senders, the button that lists them.
func (m *messageModeration) option(o *moderationOption, title string, l localization.Catalog, inset int) []layout.Widget {
	box := moderationBox(o.box, title)
	if m.single() {
		if inset == 0 {
			return []layout.Widget{box}
		}
		return []layout.Widget{func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 28}.Layout(gtx, box)
		}}
	}
	rows := []layout.Widget{withExpander(box, &o.more, permissionFraction(len(o.people.GetValues()), len(o.ids)), title, o.open, l)}
	if o.open {
		names := make(map[int64]string, len(m.senders))
		for _, s := range m.senders {
			names[s.chat.ID] = l.ChatTitle(s.chat)
		}
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 28}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return o.people.Layout(gtx, names) })
		})
	}
	return rows
}

func moderationBox(box *checkbox.Checkboxes[string], title string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return box.Layout(gtx, map[string]string{"all": title})
	}
}

// withExpander has at the end of row a button that opens what is under it.
func withExpander(row layout.Widget, s *surface, count, title string, open bool, l localization.Catalog) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		name := l.Format("moderate.expand", map[string]string{"option": title})
		if open {
			name = l.Format("moderate.collapse", map[string]string{"option": title})
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Flexed(1, row),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return expander(gtx, s, count, name, open, scheme(gtx).SurfaceVariant.OnColor)
			}))
	}
}

// expander is a button of text with an arrow to where what it opens goes.
func expander(gtx layout.Context, s *surface, text, name string, open bool, col token.MatColor) layout.Dimensions {
	var icon wdk.IconWidget = iconExpandMore
	if open {
		icon = iconExpandLess
	}
	macro := op.Record(gtx.Ops)
	gtx.Constraints.Min = image.Point{}
	dims := layout.Inset{Top: 7, Bottom: 7, Left: 10, Right: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		px := gtx.Dp(18)
		gtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-px-gtx.Dp(4))
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, text, token.TypestyleLabelLarge, col, 2)
			}),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return icon(gtx, col) })
			}))
	})
	call := macro.Stop()
	style := surfaceStyle{radius: gtx.Dp(8), background: col.SetOpacity(0), content: col, button: name}
	return s.Layout(gtx, dims.Size, style, func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return dims
	})
}
