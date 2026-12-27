// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/scroll"

	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/unit"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// boostsPage is what a chat's admins see of its boosts, Telegram Desktop's
// Info::Boosts: the level, an overview, the link to boost from, and who boosts.
type boostsPage struct {
	store      model.BoostStore
	chats      model.Store
	avatar     avatarLayout
	invalidate func()
	profile    func(model.Chat)

	modal               modal
	list                scroll.List
	chat                model.Chat
	ctx                 context.Context
	stop                context.CancelFunc
	results             chan boostsResult
	status              *model.BoostStatus
	err                 error
	loader              loadingIndicator
	gauge               boostGauge
	share               linkShare
	close, retry        surface
	link, copy, forward surface
	tabs                tabRow
	// rules are what boosts do in a group, nil for a channel and until they
	// come.
	rules *boostRules
	// boosters are all of them, and the gifted ones.
	boosters  [2]boosterList
	tab       int
	layingOut bool
}

type boosterList struct {
	rows    []*boosterRow
	total   int
	next    string
	loading bool
	err     error
	more    surface
	loader  loadingIndicator
}

type boosterRow struct {
	model.Boost
	button surface
}

// boostsResult is the status, or a page of a list.
type boostsResult struct {
	status *model.BoostStatus
	list   int
	page   model.BoostPage
	rules  *model.BoostRules
	err    error
}

// What a boostsResult is of, when not a list.
const (
	boostsOfStatus = -1
	boostsOfRules  = -2
)

func (d *boostsPage) shown() bool { return d != nil && d.modal.Shown() }

func (d *boostsPage) open(chat model.Chat) {
	if d.shown() {
		d.dismiss()
	}
	d.chat = chat
	d.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	d.modal.Open()
	d.load()
}

func (d *boostsPage) dismiss() {
	if d.stop != nil {
		d.stop()
	}
	d.rules.flush()
	*d = boostsPage{store: d.store, chats: d.chats, avatar: d.avatar, invalidate: d.invalidate, profile: d.profile}
}

func (d *boostsPage) recoverFrame() bool {
	if d == nil || !d.layingOut {
		return false
	}
	d.dismiss()
	return true
}

func (d *boostsPage) load() {
	if d.stop != nil {
		d.stop()
	}
	d.ctx, d.stop = context.WithCancel(context.Background())
	// The status, the rules and a page of each list may be on their way at once.
	d.results = make(chan boostsResult, 2+len(d.boosters))
	d.rules.flush()
	d.status, d.err, d.rules, d.boosters = nil, nil, nil, [2]boosterList{}
	store, chat := d.store, d.chat.ID
	d.run(boostsResult{list: boostsOfStatus}, func(ctx context.Context, r *boostsResult) error {
		status, err := store.BoostStatus(ctx, chat)
		r.status = &status
		return err
	})
	if d.chat.Kind == model.KindGroup {
		d.run(boostsResult{list: boostsOfRules}, func(ctx context.Context, r *boostsResult) error {
			rules, err := store.BoostRules(ctx, chat)
			r.rules = &rules
			return err
		})
	}
	d.fetch(0)
	d.fetch(1)
}

// run asks for what r is of, off the frame.
func (d *boostsPage) run(r boostsResult, ask func(context.Context, *boostsResult) error) {
	parent, results, invalidate := d.ctx, d.results, d.invalidate
	go func() {
		defer invalidate()
		defer crash.Recover("boosts", func(e *crash.Panic) { r.err = e; results <- r })
		ctx, cancel := context.WithTimeout(parent, boostTimeout)
		defer cancel()
		r.err = ask(ctx, &r)
		results <- r
	}()
}

func (d *boostsPage) fetch(i int) {
	b := &d.boosters[i]
	if b.loading {
		return
	}
	b.loading, b.err = true, nil
	store, chat, offset := d.store, d.chat.ID, b.next
	d.run(boostsResult{list: i}, func(ctx context.Context, r *boostsResult) (err error) {
		r.page, err = store.Boosters(ctx, chat, i == 1, offset)
		return err
	})
}

func (d *boostsPage) take(r boostsResult) {
	if r.list == boostsOfRules {
		// Without them the page has all the rest.
		if r.err == nil && r.rules.Can && (r.rules.Limited || r.rules.ToLift > 0) {
			d.rules = newBoostRules(d.store, d.chat.ID, *r.rules, d.invalidate)
		}
		return
	}
	if r.list == boostsOfStatus {
		if d.err = r.err; r.err == nil {
			d.status = r.status
		}
		return
	}
	b := &d.boosters[r.list]
	b.loading, b.err = false, r.err
	if r.err != nil {
		return
	}
	b.total = r.page.Total
	if r.page.Next == b.next {
		// The same page again: there are no more.
		r.page.Next = ""
	}
	b.next = r.page.Next
	for _, boost := range r.page.Boosts {
		b.rows = append(b.rows, &boosterRow{Boost: boost})
	}
}

// listed are the lists that have anything to show, or may yet.
func (d *boostsPage) listed() []int {
	var out []int
	for i := range d.boosters {
		if b := &d.boosters[i]; b.total > 0 || b.err != nil {
			out = append(out, i)
		}
	}
	return out
}

func (d *boostsPage) update(gtx layout.Context, l localization.Catalog) {
	for done := false; !done; {
		select {
		case r := <-d.results:
			d.take(r)
		default:
			done = true
		}
	}
	d.rules.update(gtx, func(err error) { d.modal.Toast(boostErrorText(l, err)) })
	if d.modal.closing || d.share.modal.Shown() {
		return
	}
	if d.close.Clicked(gtx) {
		d.modal.Close()
	}
	if d.retry.Clicked(gtx) && d.err != nil {
		d.load()
		return
	}
	if d.status == nil {
		return
	}
	link := d.link.Clicked(gtx)
	if d.copy.Clicked(gtx) || link {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(d.status.Link))})
		d.modal.Toast(l.T("info.link_copied"))
	}
	if d.forward.Clicked(gtx) {
		d.share.begin(gtx, d.chats, d.status.Link)
	}
	listed := d.listed()
	if len(listed) == 1 {
		d.tab = listed[0]
	} else if tab, ok := d.tabs.Clicked(gtx, d.tab, len(listed)); ok {
		d.tab = tab
	}
	b := &d.boosters[d.tab]
	if b.more.Clicked(gtx) {
		d.fetch(d.tab)
	}
	for _, row := range b.rows {
		if row.button.Clicked(gtx) {
			d.press(row, l)
		}
	}
}

// press opens who boosts, or tells why there is nobody to open.
func (d *boostsPage) press(row *boosterRow, l localization.Catalog) {
	switch {
	case row.User.ID != 0:
		d.modal.Close()
		if d.profile != nil {
			d.profile(row.User)
		}
	case !row.Unclaimed:
		d.modal.Toast(l.T("boost.pending_about"))
	}
}

func (d *boostsPage) layout(gtx layout.Context, l localization.Catalog) {
	if !d.shown() {
		return
	}
	d.layingOut = true
	d.update(gtx, l)
	under := gtx
	if d.share.modal.Shown() {
		under = gtx.Disabled()
	}
	shown := d.modal.Layout(under, false, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Max
		if size.X >= gtx.Dp(listMinWidth+pageMinWidth) {
			size = image.Pt(min(size.X, gtx.Dp(560)), min(size.Y, gtx.Dp(760)))
		}
		// As high as what it holds, up to the room there is.
		gtx.Constraints = layout.Constraints{Min: image.Pt(size.X, 0), Max: size}
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return giftSendHead(gtx, l.T("boost.title"), &d.close, l)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return d.body(gtx, l)
				}))
		}, 0)
	})
	if d.share.modal.Shown() {
		d.share.draw(gtx, l, d.avatar, d.modal.Toast, d.invalidate)
	}
	if !shown {
		d.dismiss()
	}
	d.layingOut = false
}

func (d *boostsPage) body(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if d.err != nil {
		return boostRetry(gtx, l, d.err, &d.retry)
	}
	if d.status == nil {
		return boostLoading(gtx, &d.loader, l, 200)
	}
	inset := layout.Inset{Top: 4, Left: 12, Right: 12, Bottom: 8}
	parts := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
			return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return card(gtx, func(gtx layout.Context) layout.Dimensions { return d.overview(gtx, l) }, 16)
			})
		},
	}
	if len(d.status.Prepaid) > 0 {
		parts = append(parts, func(gtx layout.Context) layout.Dimensions {
			return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return card(gtx, func(gtx layout.Context) layout.Dimensions { return d.prepaid(gtx, l) }, 16)
			})
		})
	}
	parts = append(parts, func(gtx layout.Context) layout.Dimensions {
		return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return card(gtx, func(gtx layout.Context) layout.Dimensions { return d.linkCard(gtx, l) }, 16)
		})
	})
	if d.rules != nil {
		parts = append(parts, func(gtx layout.Context) layout.Dimensions {
			return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return d.rules.height.Card(gtx, func(gtx layout.Context) layout.Dimensions { return d.rules.layout(gtx, l) }, 8)
			})
		})
	}
	listed := d.listed()
	tail := 0
	if len(listed) > 0 {
		parts = append(parts, func(gtx layout.Context) layout.Dimensions { return d.listHead(gtx, l, listed) })
		tail = len(d.boosters[d.tab].rows) + 1
	} else if d.boosters[0].loading {
		parts = append(parts, func(gtx layout.Context) layout.Dimensions {
			return boostLoading(gtx, &d.boosters[0].loader, l, 80)
		})
	}
	return d.list.Layout(gtx, len(parts)+tail, func(gtx layout.Context, i int) layout.Dimensions {
		if i < len(parts) {
			return parts[i](gtx)
		}
		return layout.Inset{Left: 16, Right: 16, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			b := &d.boosters[d.tab]
			if i -= len(parts); i < len(b.rows) {
				return d.booster(gtx, l, b.rows[i])
			}
			return b.end(gtx, l)
		})
	})
}

func boostHint(gtx layout.Context, s string) layout.Dimensions {
	return label(gtx, s, token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 0)
}

func (d *boostsPage) overview(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	s := d.status
	muted := scheme(gtx).SurfaceVariant.OnColor
	cell := func(value, note, key string) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions { return metricCell(gtx, value, note, l.T(key), muted) }
	}
	cells := []layout.Widget{cell(strconv.Itoa(s.Level), "", "boost.metric.level")}
	if s.Members > 0 {
		share := math.Round(1000*float64(s.Premium)/float64(s.Members)) / 10
		value := groupDigits(s.Premium)
		if s.Premium > 0 {
			// Telegram rounds it.
			value = "≈ " + value
		}
		cells = append(cells, cell(value, statsNumber(l, share)+"%", boostKey("boost.metric.premium", d.chat.Kind)))
	}
	cells = append(cells, cell(groupDigits(s.Boosts), "", "boost.metric.boosts"), cell(groupDigits(s.Left()), "", "boost.metric.left"))
	return metricGrid(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return d.gauge.layout(gtx, l, s.BoostCounters, d.modal.Entered())
		})
	}, cells...)
}

// prepaid lists the giveaways paid for: the client starts none, so they are
// only told of.
func (d *boostsPage) prepaid(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	rows := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return label(gtx, l.T("boost.prepaid"), token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
	})}
	for _, g := range d.status.Prepaid {
		title := l.Count("boost.prepaid_premium", g.Winners, nil)
		about := l.Count("boost.prepaid_months", g.Months, nil)
		if g.Stars > 0 {
			title = l.T("boost.prepaid_one")
			about = l.Count("boost.prepaid_stars", g.Winners, map[string]string{"amount": l.Count("gift.stars", int(g.Stars), nil)})
		}
		rows = append(rows, vspace(10), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return boostDisc(gtx, iconGift, 36) }),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return statsHeading(gtx, title, about) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if g.Boosts == 0 {
						return layout.Dimensions{}
					}
					return boostCount(gtx, g.Boosts)
				}))
		}))
	}
	rows = append(rows, vspace(10), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return boostHint(gtx, l.T("boost.prepaid_about")) }))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

func (d *boostsPage) linkCard(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	button := func(s *surface, key string) layout.FlexChild {
		return layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return filledButton(gtx, s, l.T(key)) })
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("boost.link"), token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
		}),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return boostLink(gtx, &d.link, d.status.Link)
		}),
		vspace(10),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx, button(&d.copy, "info.copy_link"), layout.Rigid(layout.Spacer{Width: 8}.Layout), button(&d.forward, "rich.share"))
		}),
		vspace(10),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return boostHint(gtx, l.T(boostKey("boost.link_about", d.chat.Kind)))
		}))
}

// listHead is over who boosts: a title, or tabs when there are gifts too.
func (d *boostsPage) listHead(gtx layout.Context, l localization.Catalog, listed []int) layout.Dimensions {
	titles := make([]string, len(listed))
	for i, list := range listed {
		titles[i] = l.Count([...]string{"boost.boosts", "boost.gifts"}[list], d.boosters[list].total, nil)
	}
	return layout.Inset{Top: 8, Left: 28, Right: 28, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if len(titles) == 1 {
					return label(gtx, titles[0], token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 1)
				}
				return exact(gtx, image.Pt(gtx.Constraints.Max.X, gtx.Dp(44)), func(gtx layout.Context) layout.Dimensions {
					return d.tabs.Layout(gtx, titles, d.tab)
				})
			}),
			vspace(6),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return boostHint(gtx, l.T(boostKey("boost.list_about", d.chat.Kind)))
			}))
	})
}

// end is under the rows of a list: more of them, or why they did not come.
func (b *boosterList) end(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	switch {
	case b.loading:
		return boostLoading(gtx, &b.loader, l, 48)
	case b.err != nil:
		return boostRetry(gtx, l, b.err, &b.more)
	case b.next == "":
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(8))}
	}
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		return textButton(gtx, &b.more, l.T("rich.show_more"))
	})
}

// boostDisc draws an icon in a round of the theme's color, where a row has no
// avatar.
func boostDisc(gtx layout.Context, icon wdk.IconWidget, side unit.Dp) layout.Dimensions {
	sc := scheme(gtx)
	d := gtx.Dp(side)
	size := image.Pt(d, d)
	fillRounded(gtx, sc.SecondaryContainer.Color, size, d/2)
	px := d * 6 / 10
	offset(gtx, image.Pt((d-px)/2, (d-px)/2), func(gtx layout.Context) layout.Dimensions {
		return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return icon(gtx, sc.SecondaryContainer.OnColor) })
	})
	return layout.Dimensions{Size: size}
}

// boostCount draws how many boosts one counts for.
func boostCount(gtx layout.Context, n int) layout.Dimensions {
	return boostPill(gtx, iconBoost, strconv.Itoa(n), scheme(gtx).PrimaryContainer)
}

func (d *boostsPage) booster(gtx layout.Context, l localization.Catalog, row *boosterRow) layout.Dimensions {
	sc := scheme(gtx)
	name, icon := l.ChatTitle(row.User), wdk.IconWidget(nil)
	detail := l.Format("boost.expires", map[string]string{"date": statsDate(l, row.Expires, true)})
	if row.User.ID == 0 {
		// Nobody has it yet, or did not take it.
		switch {
		case row.Stars > 0:
			name, icon = l.Count("gift.stars", int(row.Stars), nil), iconGift
		case row.Unclaimed:
			name, icon = l.T("boost.unclaimed"), iconUserID
		default:
			name, icon = l.T("boost.pending"), iconUserID
		}
		if row.Stars == 0 {
			months := int(row.Expires.Sub(row.Date) / (30 * 24 * time.Hour))
			detail = l.Count("duration.months", months, nil) + " · " + statsDate(l, row.Date, true)
		}
	}
	kind := ""
	switch {
	case row.Giveaway:
		kind = l.T("boost.giveaway")
	case row.Gift:
		kind = l.T("boost.gift")
	}
	if kind != "" && gtx.Constraints.Max.X < gtx.Dp(400) {
		// A phone has no room for the word beside the name: the detail has it.
		detail = kind + " · " + statsDate(l, row.Expires, true)
		kind = ""
	}
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(reactedRow))
	return row.button.Layout(gtx, size, surfaceStyle{button: name, radius: gtx.Dp(12), content: sc.Surface.OnColor}, func(gtx layout.Context) layout.Dimensions {
		return statsRowContent(gtx, size, 8, func(gtx layout.Context) layout.Dimensions {
			tail := func(w layout.Widget) layout.FlexChild {
				return layout.Rigid(func(gtx layout.Context) layout.Dimensions { return layout.Inset{Left: 8}.Layout(gtx, w) })
			}
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if icon != nil {
						return boostDisc(gtx, icon, 36)
					}
					if d.avatar == nil {
						return avatar(gtx, row.User.ID, row.User.Kind, name, 36)
					}
					return d.avatar(gtx, row.User.ID, row.User.Kind, name, 36)
				}),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, name, token.TypestyleBodyLarge, sc.Surface.OnColor, 1)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, detail, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
						}))
				}),
			}
			if row.Multiplier > 1 {
				children = append(children, tail(func(gtx layout.Context) layout.Dimensions { return boostCount(gtx, row.Multiplier) }))
			}
			if kind != "" {
				children = append(children, tail(func(gtx layout.Context) layout.Dimensions {
					return boostPill(gtx, iconGift, kind, sc.TertiaryContainer)
				}))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
		})
	})
}
