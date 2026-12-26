// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"cmp"
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/search"
	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type usageView struct {
	browser       storageBrowser
	profiles      map[model.StorageShare]*surface
	cleanup       cleanupView
	rules         mediaRules
	messages      clearMessages
	loading       loadingIndicator
	service       model.StorageService
	invalidate    func()
	cancel        context.CancelFunc
	pending       chan model.StorageSnapshot
	snap          *model.StorageSnapshot
	current       string
	scopes        tabRow
	scope         int
	refresh       surface
	other, more   settingsItem
	totals        model.StorageTotals
	categories    []model.StorageCategory
	rows          [model.StorageMisc + 1]selectionControl
	picked        [model.StorageMisc + 1]bool
	expanded      bool
	chats         []model.ChatStorage
	visible       []int
	chatRows      []*settingsItem
	marks         []*selectionControl
	selected      map[string]map[int64]bool
	selectedBytes int64
	detail        *model.ChatStorage
	filter        *search.Search
	// turn turns the arrow of Other as it opens; unfold is the height of
	// the categories under it.
	turn   wdk.FloatTween
	unfold heightTransition
	// apps is the head of the Mini App profiles, open when appsOpen;
	// decoders opens the integrations, where they are set.
	apps, decoders surface
	// plainDecoders is set where the integrations are not shown.
	plainDecoders bool
	appsOpen      bool
	appsTurn      wdk.FloatTween
	appsUnfold    heightTransition
	// footprint is all the application keeps, at the last scan, which the
	// row of the main settings shows; leaving the page keeps it.
	footprint int64
	// avatar draws a chat's photo, as the chat list does; nil draws its
	// initials. Leaving the page keeps it.
	avatar avatarLayout
	// left is told when the page is left, for the photos to be let go.
	left     func()
	query    string
	limit    int
	hover    int
	diameter int
}

func (u *usageView) leave() {
	u.browser.stop()
	u.cleanup.dismiss()
	u.messages.dismiss()
	if u.cancel != nil {
		u.cancel()
	}
	*u = usageView{service: u.service, invalidate: u.invalidate, plainDecoders: u.plainDecoders, hover: -1, footprint: u.footprint, avatar: u.avatar, left: u.left, rules: mediaRules{prefs: u.rules.prefs, chats: u.rules.chats}}
	if u.left != nil {
		u.left()
	}
}

// Each scan publishes only to its own channel. A late reply cannot reach
// a reopened page or replace the result of a more recent refresh.
func (p *settingsPage) scanUsage() {
	u := &p.usage
	if u.service == nil {
		return
	}
	if u.cancel != nil {
		u.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan model.StorageSnapshot, 1)
	u.pending, u.cancel = ch, cancel
	if p.accountID != nil {
		u.current = p.accountID()
	}
	service, current, invalidate := u.service, u.current, u.invalidate
	go func() {
		defer crash.Recover("storage usage", func(*crash.Panic) {
			select {
			case ch <- model.StorageSnapshot{Partial: true}:
			default:
			}
			if invalidate != nil {
				invalidate()
			}
		})
		snap := service.Storage(ctx, current)
		if ctx.Err() == nil {
			ch <- snap
			if invalidate != nil {
				invalidate()
			}
		}
	}()
}

func (u *usageView) rebuild() {
	u.totals = model.StorageTotals{}
	u.chats = nil
	u.selected = map[string]map[int64]bool{}
	u.profiles = map[model.StorageShare]*surface{}
	u.selectedBytes = 0
	u.filter = search.Bar()
	u.filter.LeadingIcon.Icon = iconSearch
	u.query = ""
	u.limit = 20
	if u.snap != nil {
		for _, a := range u.snap.Accounts {
			if a.Locked || a.Failed || u.scope == 0 && a.ID != u.current {
				continue
			}
			u.selected[a.ID] = map[int64]bool{}
			u.totals.Add(a.StorageTotals)
			u.chats = append(u.chats, a.Chats...)
		}
	}
	slices.SortStableFunc(u.chats, func(a, b model.ChatStorage) int { return cmp.Compare(b.Bytes, a.Bytes) })
	u.breakdown(nil)
	u.filterChats()
}

func (u *usageView) breakdown(chat *model.ChatStorage) {
	u.detail = chat
	u.expanded = false
	u.hover = -1
	clear(u.picked[:])
	for i := range u.rows {
		u.rows[i].selection = wdk.FloatTween{}
	}
	u.categories = nil
	t := u.summary()
	for k, a := range t.Categories {
		if a.Bytes > 0 {
			u.categories = append(u.categories, model.StorageCategory(k))
		}
	}
	u.resetBrowser()
	slices.SortStableFunc(u.categories, func(i, j model.StorageCategory) int { return cmp.Compare(t.Categories[j].Bytes, t.Categories[i].Bytes) })
}

func (u *usageView) summary() *model.StorageTotals {
	if u.detail != nil {
		return &u.detail.StorageTotals
	}
	return &u.totals
}

func (u *usageView) filterChats() {
	// Filtering can put another chat in the same visible row.
	for _, m := range u.marks {
		m.selection = wdk.FloatTween{}
	}
	u.visible = nil
	for i, c := range u.chats {
		if !strings.Contains(strings.ToLower(c.Title), u.query) {
			continue
		}
		u.visible = append(u.visible, i)
		if len(u.visible) > u.limit {
			break
		}
	}
	for len(u.chatRows) < len(u.visible) {
		u.chatRows = append(u.chatRows, new(settingsItem))
		u.marks = append(u.marks, new(selectionControl))
	}
}

func (p *settingsPage) backUsage() {
	if p.usage.cleanup.dialog.Shown() {
		p.usage.cleanup.dismiss()
		return
	}
	if p.usage.messages.dialog.Shown() {
		p.usage.messages.dismiss()
		return
	}
	if v := &p.usage.rules; v.shown() {
		if v.picker.Shown() {
			v.picker.Close()
		} else {
			v.dialog.Close()
		}
		return
	}
	if p.usage.detail != nil {
		p.usage.breakdown(nil)
	} else if p.section == settingsStorage {
		p.usage.leave()
		p.show(settingsData)
	} else {
		p.open()
	}
	p.list.Position = layout.Position{}
}

func (p *settingsPage) updateUsage(gtx layout.Context, l localization.Catalog) {
	if p.usage.cleanup.dialog.Shown() {
		p.updateCleanup(gtx, l)
		return
	}
	if p.usage.messages.dialog.Shown() {
		p.updateMessages(gtx, l)
		return
	}
	u := &p.usage
	if p.updateRules(gtx, l) {
		return
	}
	select {
	case snap := <-u.pending:
		u.pending = nil
		if u.snap == nil || snap.Generation >= u.snap.Generation || snap.Partial && snap.Generation == 0 {
			u.snap = &snap
			u.footprint = 0
			for _, v := range snap.Volumes {
				u.footprint += v.Used
			}
			// What is open stays so, or the page would move under the
			// pointer: the chat, the categories, the search and the page
			// of files. What was picked to be cleared may be gone.
			first := u.filter == nil
			detail, expanded, files := u.detail, u.expanded, u.browser.state()
			filter, query, limit := u.filter, u.query, u.limit
			u.rebuild()
			if !first {
				u.filter, u.query, u.limit = filter, query, limit
				u.filterChats()
			}
			if detail != nil {
				// While it has anything.
				for i := range u.chats {
					if c := &u.chats[i]; c.Account == detail.Account && c.ID == detail.ID {
						u.breakdown(c)
						break
					}
				}
			}
			if (detail != nil) == (u.detail != nil) {
				u.expanded = expanded
				u.restoreBrowser(files)
			}
		}
	default:
	}
	if e, ok := gtx.Event(key.Filter{Name: key.NameEscape}); ok && e.(key.Event).State == key.Press {
		p.backUsage()
		return
	}
	if p.section != settingsStorage {
		return
	}
	if cleaner, ok := u.service.(model.ProfileCleaner); ok && u.appsOpen && u.pending == nil {
		for sh, button := range u.profiles {
			if button.Clicked(gtx) {
				v := &u.cleanup
				v.profile = true
				v.irreversible = false
				v.planning = nil
				v.scope = profileName(l, sh)
				if p.isPrivate() {
					v.scope = l.T("usage.share_miniapps")
				} else if !sh.Legacy && !sh.Sites {
					for _, a := range u.snap.Accounts {
						if a.ID == sh.Account {
							v.scope += " · " + a.Name
						}
					}
				}
				v.plan = model.CleanupPlan{Ordinary: model.StorageAmount{Bytes: sh.Bytes, Count: 1}, Run: func(ctx context.Context, _ bool, _ func(int64)) model.CleanupResult {
					return cleaner.ClearProfile(ctx, sh)
				}}
				v.open()
				return
			}
		}
	}
	if u.cleanup.clear.Clicked(gtx) {
		p.askCleanup(l, false)
		return
	}
	if u.cleanup.chats.Clicked(gtx) {
		p.askCleanup(l, true)
		return
	}
	if u.messages.row.Clicked(gtx) {
		p.askMessages(l)
		return
	}
	if u.refresh.Clicked(gtx) {
		p.scanUsage()
	}
	if u.snap == nil {
		return
	}
	if i, ok := u.scopes.Clicked(gtx, u.scope, 2); ok {
		u.scope = i
		u.rebuild()
	}
	if u.other.Clicked(gtx) {
		u.expanded = !u.expanded
	}
	if u.apps.Clicked(gtx) {
		u.appsOpen = !u.appsOpen
	}
	if u.decoders.Clicked(gtx) {
		// The decoders are set in the integrations; back comes here.
		p.show(settingsIntegrations)
		p.from = settingsStorage
		return
	}
	for i := range u.rows {
		if u.rows[i].Clicked(gtx) {
			u.picked[i] = !u.picked[i]
		}
	}
	for {
		e, ok := gtx.Event(pointer.Filter{Target: &u.diameter, Kinds: pointer.Move | pointer.Enter | pointer.Leave})
		if !ok {
			break
		}
		ev := e.(pointer.Event)
		u.hover = -1
		x, y := float64(ev.Position.X)-float64(u.diameter)/2, float64(ev.Position.Y)-float64(u.diameter)/2
		r := math.Hypot(x, y)
		if ev.Kind == pointer.Leave || r < float64(u.diameter)/2-float64(gtx.Dp(25)) {
			continue
		}
		fraction := math.Mod(math.Atan2(y, x)+2.5*math.Pi, 2*math.Pi) / (2 * math.Pi)
		t := u.summary()
		for _, k := range u.categories {
			fraction -= float64(t.Categories[k].Bytes) / float64(t.Bytes)
			if fraction <= 0 {
				u.hover = int(k)
				break
			}
		}
	}
	if p.updateBrowser(gtx, l) || u.detail != nil {
		return
	}
	u.filter.Submitted(gtx)
	if u.filter.TrailingIcon.Clickable.Clicked(gtx) {
		u.filter.ClearText()
		u.filter.Focus(gtx)
	}
	q := strings.ToLower(strings.TrimSpace(u.filter.GetText()))
	if p.isPrivate() {
		q = ""
	}
	if q != u.query {
		u.query = q
		u.limit = 20
		u.filterChats()
	}
	if u.more.Clicked(gtx) {
		u.limit += 20
		u.filterChats()
	}
	for j, i := range u.visible {
		if u.marks[j].Clicked(gtx) {
			c := u.chats[i]
			ids := u.selected[c.Account]
			if ids[c.ID] {
				delete(ids, c.ID)
			} else {
				ids[c.ID] = true
			}
			u.selectedBytes = 0
			for i := range u.snap.Accounts {
				a := &u.snap.Accounts[i]
				u.selectedBytes += a.SelectedBytes(u.selected[a.ID])
			}
		}
		if u.chatRows[j].Clicked(gtx) {
			u.breakdown(&u.chats[i])
			p.list.Position = layout.Position{}
			break
		}
	}
}

func usageSize(l localization.Catalog, n int64) string {
	if n >= 1<<40 {
		return fmt.Sprintf("%.1f %s", float64(n)/(1<<40), l.T("usage.tb"))
	}
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f %s", float64(n)/(1<<30), l.T("usage.gb"))
	}
	return sizeText(l, n)
}

var usageKeys = [...]string{"usage.photos", "usage.videos", "usage.gifs", "usage.files", "usage.music", "usage.voice", "usage.stories", "usage.stickers", "usage.avatars", "usage.misc"}
var usageColors = [...]color.NRGBA{
	{62, 154, 236, 255}, {133, 102, 228, 255}, {229, 92, 158, 255}, {242, 160, 52, 255}, {42, 183, 146, 255}, {223, 100, 77, 255}, {42, 185, 211, 255}, {173, 189, 62, 255}, {101, 119, 216, 255}, {164, 122, 103, 255},
}

// actions are the buttons under the categories: what clears the cache at the
// start and, over the whole account, what counts it again at the end, or one
// under the other where they do not fit.
func (u *usageView) actions(l localization.Catalog, cached bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		record := func(w layout.Widget) (op.CallOp, image.Point) {
			macro := op.Record(gtx.Ops)
			inner := gtx
			inner.Constraints.Min = image.Point{}
			dims := w(inner)
			return macro.Stop(), dims.Size
		}
		var start, end op.CallOp
		var a, b image.Point
		if cached {
			start, a = record(u.clearButton(l, false))
		}
		if u.detail == nil {
			end, b = record(func(gtx layout.Context) layout.Dimensions {
				return textButton(gtx, &u.refresh, l.T("usage.refresh"))
			})
		}
		size := image.Pt(gtx.Constraints.Max.X, max(a.Y, b.Y))
		at := image.Pt(size.X-b.X, 0)
		if a.X+b.X+gtx.Dp(8) > size.X {
			at = image.Pt(0, a.Y)
			size.Y = a.Y + b.Y
		}
		start.Add(gtx.Ops)
		offset(gtx, at, func(layout.Context) layout.Dimensions {
			end.Add(gtx.Ops)
			return layout.Dimensions{Size: b}
		})
		return layout.Dimensions{Size: size}
	}
}

func (u *usageView) ring(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	d := min(gtx.Dp(196), gtx.Constraints.Max.X)
	u.diameter = d
	t := u.summary()
	size := image.Pt(d, d)
	defer clip.Ellipse{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &u.diameter)
	semantic.DescriptionOp(l.T("usage.chart")).Add(gtx.Ops)
	start := -math.Pi / 2
	var picked int64
	for _, k := range u.categories {
		a := t.Categories[k]
		sweep := 2 * math.Pi * float64(a.Bytes) / float64(t.Bytes)
		ink := usageColors[k]
		if u.picked[k] {
			picked += a.Bytes
		}
		inset := gtx.Dp(4)
		if u.hover == int(k) || u.rows[k].click.Hovered() || u.picked[k] {
			inset = 0
		}
		gap := min(.025, sweep*.12)
		if len(u.categories) == 1 {
			gap = 0
		}
		// A stroked arc has round caps that hide the smallest categories.
		var path clip.Path
		path.Begin(gtx.Ops)
		center := float64(d) / 2
		steps := max(2, int(math.Ceil(sweep*24)))
		point := func(i, inset int) f32.Point {
			angle := start + gap/2 + (sweep-gap)*float64(i)/float64(steps)
			r := center - float64(inset)
			return f32.Pt(float32(center+r*math.Cos(angle)), float32(center+r*math.Sin(angle)))
		}
		path.MoveTo(point(0, inset))
		for i := 1; i <= steps; i++ {
			path.LineTo(point(i, inset))
		}
		for i := steps; i >= 0; i-- {
			path.LineTo(point(i, gtx.Dp(23)))
		}
		path.Close()
		paint.FillShape(gtx.Ops, ink, clip.Outline{Path: path.End()}.Op())
		start += sweep
	}
	title, value := l.T("usage.cached"), t.Bytes
	if picked > 0 {
		title, value = l.T("usage.selected"), picked
	}
	var detail string
	if u.hover >= 0 && t.Categories[u.hover].Bytes > 0 {
		a := t.Categories[u.hover]
		title, value = l.T(usageKeys[u.hover]), a.Bytes
		detail = fmt.Sprintf("%d · %.1f%%", a.Count, 100*float64(a.Bytes)/float64(t.Bytes))
	}
	sc := scheme(gtx)
	return exact(gtx, size, func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = d * 2 / 3
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, title, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 2)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, usageSize(l, value), token.TypestyleTitleLarge, sc.Surface.OnColor, 1)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if detail == "" {
						return layout.Dimensions{}
					}
					return centeredLabel(gtx, detail, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
				}))
		})
	})
}

func (u *usageView) category(gtx layout.Context, l localization.Catalog, k model.StorageCategory) layout.Dimensions {
	t := u.summary()
	a := t.Categories[k]
	title := l.T(usageKeys[k])
	value := fmt.Sprintf("%s · %.1f%%", usageSize(l, a.Bytes), 100*float64(a.Bytes)/float64(t.Bytes))
	style := surfaceStyle{button: title + ", " + value, role: semantic.CheckBox, checkable: true, selected: u.picked[k]}
	return u.legendRow(gtx, &u.rows[k].surface, style, func(gtx layout.Context) layout.Dimensions {
		d := gtx.Dp(12)
		paint.FillShape(gtx.Ops, usageColors[k], clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
		return layout.Dimensions{Size: image.Pt(d, d)}
	}, title, value, func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return u.rows[k].mark(gtx, u.picked[k]) })
	})
}

// otherRow is the head of the categories folded under Other, as the
// collapsible blocks of a message are (article_blocks.go): its arrow turns
// from down to up as they open.
func (u *usageView) otherRow(gtx layout.Context, l localization.Catalog, n int64) layout.Dimensions {
	t := u.summary()
	title := l.T("usage.more_categories")
	value := fmt.Sprintf("%s · %.1f%%", usageSize(l, n), 100*float64(n)/float64(t.Bytes))
	key := "text.expand_quote"
	if u.expanded {
		key = "text.collapse_quote"
	}
	style := surfaceStyle{button: title + ", " + value + ", " + l.T(key)}
	return u.legendRow(gtx, &u.other.surface, style, nil, title, value, turningArrow(&u.turn, u.expanded))
}

// turningArrow is the arrow of an accordion's head, which turns from down
// to up as it opens, as a message's collapsible block's does.
func turningArrow(tween *wdk.FloatTween, open bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		target := float32(0)
		if open {
			target = 1
		}
		tween.Duration, tween.Easing = heightDuration, &token.EasingStandard
		turn := tween.AnimateFor(gtx, wdk.AnimationHeight, target)
		icon := gtx.Dp(24)
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			center := f32.Pt(float32(icon)/2, float32(icon)/2)
			defer op.Affine(f32.AffineId().Rotate(center, turn*math.Pi)).Push(gtx.Ops).Pop()
			return exact(gtx, image.Pt(icon, icon), func(gtx layout.Context) layout.Dimensions {
				return iconExpandMore(gtx, scheme(gtx).SurfaceVariant.OnColor)
			})
		})
	}
}

// unfolding draws rows under an accordion's head, as tall as transition
// lets them be: none when closed, all when open, and between as it moves.
func unfolding(gtx layout.Context, transition *heightTransition, open bool, rows []layout.Widget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	inner := gtx
	inner.Constraints.Min.Y = 0
	children := make([]layout.FlexChild, len(rows))
	for i, w := range rows {
		children[i] = layout.Rigid(w)
	}
	dims := layout.Flex{Axis: layout.Vertical}.Layout(inner, children...)
	call := macro.Stop()
	target := 0
	if open {
		target = dims.Size.Y
	}
	h := min(transition.Value(gtx, target, true), dims.Size.Y)
	if h > 0 {
		area := clip.Rect{Max: image.Pt(dims.Size.X, h)}.Push(gtx.Ops)
		call.Add(gtx.Ops)
		area.Pop()
	}
	return layout.Dimensions{Size: image.Pt(dims.Size.X, h)}
}

// legendRow is a row of the legend: its mark, its name over its size,
// and what ends it, centred in a plate of 52 dp that takes the clicks.
func (u *usageView) legendRow(gtx layout.Context, s *surface, style surfaceStyle, mark layout.Widget, title, value string, end layout.Widget) layout.Dimensions {
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(52))
	style.radius, style.content = gtx.Dp(12), sc.Surface.OnColor
	if s == nil {
		// A row that does nothing is drawn without a plate that would say
		// it does.
		gtx.Constraints = layout.Exact(size)
		return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return legendContent(gtx, mark, title, value, end)
		})
	}
	return s.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return legendContent(gtx, mark, title, value, end)
		})
	})
}

// legendContent is what a legend row holds: its mark, its name over its
// size, and what ends it, centred in the height it is given.
func legendContent(gtx layout.Context, mark layout.Widget, title, value string, end layout.Widget) layout.Dimensions {
	sc := scheme(gtx)
	return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		// A Flex hands its minimum height down: the text would
		// take the whole plate, at its top.
		gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				w := gtx.Dp(26)
				if mark != nil {
					mark(gtx)
				}
				return layout.Dimensions{Size: image.Pt(w, gtx.Dp(12))}
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, title, token.TypestyleBodyMedium, sc.Surface.OnColor, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, value, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
					}))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if end == nil {
					return layout.Dimensions{}
				}
				return exact(gtx, image.Pt(gtx.Dp(24), gtx.Dp(24)), end)
			}))
	})
}

func (p *settingsPage) layoutUsage(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	u := &p.usage
	sc := scheme(gtx)
	size := func(n int64) string { return usageSize(l, n) }
	private := p.isPrivate()
	// The page is cards: what the storage holds, the data of the
	// application and the history's database, and the chats. add adds to
	// the last; newCard starts another.
	cards := [][]layout.FlexChild{nil}
	add := func(w layout.Widget) { cards[len(cards)-1] = append(cards[len(cards)-1], layout.Rigid(w)) }
	newCard := func() { cards = append(cards, nil) }
	noteWidget := func(s string) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 4, Bottom: 4, Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, s, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
			})
		}
	}
	note := func(s string) { add(noteWidget(s)) }
	headingWidget := func(s string) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 10, Bottom: 6, Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, s, token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
			})
		}
	}
	heading := func(s string) { add(headingWidget(s)) }
	browserCard := -1
	cardOf := func(index int, children []layout.FlexChild) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			content := func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			}
			if index == browserCard {
				return u.browser.tabs.card(gtx, u.browser.labels(l), u.browser.active, layout.UniformInset(8), content)
			}
			if index == 0 && u.detail == nil && u.snap != nil && len(u.snap.Accounts) > 1 {
				return u.scopes.card(gtx, []string{l.T("usage.current"), l.T("usage.all")}, u.scope, layout.UniformInset(8), content)
			}
			return card(gtx, content, 8)
		}
	}
	body := func(gtx layout.Context) layout.Dimensions {
		var children []layout.FlexChild
		for i, rows := range cards {
			if len(rows) == 0 {
				continue
			}
			if len(children) > 0 {
				children = append(children, layout.Rigid(layout.Spacer{Height: 12}.Layout))
			}
			children = append(children, layout.Rigid(cardOf(i, rows)))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
	if u.snap == nil {
		if u.pending != nil {
			add(func(gtx layout.Context) layout.Dimensions { return u.loading.centered(gtx, l, 32) })
		}
		return body(gtx)
	}
	snap := u.snap
	names := map[string]string{}
	var known int
	var database, messages, index, reusable int64
	// What could not be read is told in a plate of its own under the tabs,
	// a line an account.
	var problems []string
	for accountIndex, a := range snap.Accounts {
		name := a.Name
		if private || name == "" {
			name = fmt.Sprintf("%s %d", l.T("settings.account"), accountIndex+1)
		}
		names[a.ID] = name
		if u.scope == 0 && a.ID != u.current {
			continue
		}
		if a.Locked || a.Failed {
			why := l.T("usage.failure")
			if a.Locked {
				why = l.T("usage.locked")
			}
			problems = append(problems, name+" · "+why+" · "+size(a.Footprint))
			continue
		}
		known++
		database += a.Database
		messages += a.Messages
		index += a.Search
		reusable += a.Reusable
	}
	if snap.Partial && len(problems) == 0 {
		problems = append(problems, l.T("usage.failure"))
	}
	title := func(c model.ChatStorage) string {
		if private {
			return l.T("usage.chat")
		}
		if c.Title == "" {
			return fmt.Sprintf("%s %d", l.T("usage.chat"), c.ID)
		}
		return c.Title
	}
	if u.detail == nil {
		if len(problems) > 0 {
			add(func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(8).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return cardIn(gtx, sc.Surface.OnColor.SetOpacity(.06), func(gtx layout.Context) layout.Dimensions {
						lines := make([]layout.FlexChild, len(problems))
						for i, s := range problems {
							lines[i] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return label(gtx, s, token.TypestyleBodySmall, sc.Surface.OnColor, 0)
								})
							})
						}
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
					}, 10)
				})
			})
		}
		for i, v := range snap.Volumes {
			name := l.T("usage.device")
			if len(snap.Volumes) > 1 {
				name += fmt.Sprintf(" %d", i+1)
			}
			if v.Capacity > 0 {
				name += " · " + l.T("usage.total") + " " + size(v.Capacity)
			}
			heading(name)
			used := size(v.Used)
			if v.Estimated {
				used = "≈ " + used
			}
			text := "KomaruGram " + used
			if v.Capacity > 0 {
				add(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 4, Bottom: 4, Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						w, h := gtx.Constraints.Max.X, gtx.Dp(10)
						defer clip.UniformRRect(image.Rect(0, 0, w, h), h/2).Push(gtx.Ops).Pop()
						px := func(n int64) int { return int(float64(w) * float64(n) / float64(v.Capacity)) }
						fillRounded(gtx, sc.Surface.OnColor.SetOpacity(.09), image.Pt(w, h), 0)
						fillRounded(gtx, sc.Primary.Color.SetOpacity(.33), image.Pt(px(v.Capacity-v.Free), h), 0)
						if v.Used > 0 {
							fillRounded(gtx, sc.Primary.Color, image.Pt(max(1, px(v.Used)), h), 0)
						}
						return layout.Dimensions{Size: image.Pt(w, h)}
					})
				})
				text += "   ·   " + l.T("usage.other") + " " + size(max(0, v.Capacity-v.Free-v.Used)) + "   ·   " + l.T("usage.free") + " " + size(v.Free)
			} else {
				text += " · " + l.T("usage.capacity")
			}
			note(text)
		}
	} else {
		heading(title(*u.detail))
	}
	t := u.summary()
	if known == 0 {
		if len(problems) == 0 && (len(snap.Accounts) == 0 || u.scope == 0 && names[u.current] == "") {
			note(l.T("usage.failure"))
		}
	} else if t.Bytes == 0 {
		heading(l.T("usage.empty"))
	} else {
		cards[len(cards)-1] = append(cards[len(cards)-1], vspace(12))
		add(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return u.ring(gtx, l) })
		})
		cards[len(cards)-1] = append(cards[len(cards)-1], vspace(12))
		const shown = 4
		for j, k := range u.categories {
			if j == shown && len(u.categories) > shown+1 {
				break
			}
			add(func(gtx layout.Context) layout.Dimensions { return u.category(gtx, l, k) })
		}
		// Past five, the four largest stay and the rest fold under Other,
		// as Android's.
		if len(u.categories) > shown+1 {
			var n int64
			for _, k := range u.categories[shown:] {
				n += t.Categories[k].Bytes
			}
			add(func(gtx layout.Context) layout.Dimensions { return u.otherRow(gtx, l, n) })
			var folded []layout.Widget
			for _, k := range u.categories[shown:] {
				folded = append(folded, func(gtx layout.Context) layout.Dimensions { return u.category(gtx, l, k) })
			}
			add(func(gtx layout.Context) layout.Dimensions { return unfolding(gtx, &u.unfold, u.expanded, folded) })
		}
		if t.Protected > 0 {
			note(l.T("usage.protected") + " · " + size(t.Protected))
		}
		if t.Shared > 0 {
			note(l.T("usage.overlap") + " " + size(t.Shared))
		}
	}
	add(u.actions(l, t.Bytes > 0 && known > 0))
	if u.detail != nil && u.keeper() != nil {
		add(u.chatRule(l))
	}
	if u.detail != nil && u.messagesCleaner() != nil {
		add(u.clearMessagesRow(l, l.T("messages.of_chat")))
	}
	if u.detail == nil {
		if u.keeper() != nil {
			newCard()
			u.layoutRules(l, private, add, heading, note)
		}
		newCard()
		u.layoutShares(gtx, l, snap, names, private, add, heading)
		if database > 0 {
			heading(l.T("usage.database") + " · " + size(database))
			note(l.T("usage.messages") + " " + size(messages) + "   ·   " + l.T("usage.index") + " " + size(index) + "   ·   " + l.T("usage.reusable") + " " + size(reusable))
			if u.messagesCleaner() != nil {
				add(u.clearMessagesRow(l, size(messages)))
			}
		}
	}
	if len(u.browser.kinds) == 0 {
		return body(gtx)
	}
	newCard()
	browserCard = len(cards) - 1
	if u.browser.browsing() {
		u.layoutFiles(l, names, private, add)
		return body(gtx)
	}
	chat := add
	if u.selectedBytes > 0 {
		chat(u.clearButton(l, true))
	}
	if !private {
		u.filter.SupportingText = l.T("usage.filter")
		if u.filter.GetText() != "" {
			u.filter.TrailingIcon.Icon, u.filter.TrailingIcon.Label = iconClear, l.T("chat.clear")
		} else {
			u.filter.TrailingIcon.Icon, u.filter.TrailingIcon.Label = nil, ""
		}
		chat(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 4, Bottom: 8, Left: 4, Right: 4}.Layout(gtx, u.filter.Layout)
		})
	}
	for j, i := range u.visible {
		if j >= u.limit {
			chat(func(gtx layout.Context) layout.Dimensions {
				return u.more.Layout(gtx, iconAllChats, l.T("usage.more"), "")
			})
			break
		}
		c := u.chats[i]
		chat(func(gtx layout.Context) layout.Dimensions {
			sub := size(c.Bytes)
			if u.scope == 1 {
				sub += " · " + names[c.Account]
			}
			picked := u.selected[c.Account][c.ID]
			row := u.chatRows[j]
			// The check mark is inside the row's plate, a control of its own.
			row.trailingPx = gtx.Dp(selectionButtonSize)
			row.trailing = func(gtx layout.Context) layout.Dimensions {
				return u.marks[j].button(gtx, title(c)+", "+sub, picked)
			}
			return row.layout(gtx, func(gtx layout.Context) layout.Dimensions {
				id := c.ID
				if private {
					id = 0
				}
				if u.avatar == nil || private || c.Account != u.current {
					return avatar(gtx, id, 0, title(c), 36)
				}
				return u.avatar(gtx, id, 0, title(c), 36)
			}, gtx.Dp(36), title(c), sub)
		})
	}
	return body(gtx)
}

// layoutShares adds the rows of what the application keeps beside the
// accounts, by owner: the Mini App profiles under a head of their own,
// one a bot, site or account, the decoders with the way to their
// integrations, and the rest as they are.
func (u *usageView) layoutShares(gtx layout.Context, l localization.Catalog, snap *model.StorageSnapshot, names map[string]string, private bool, add func(layout.Widget), heading func(string)) {
	kinds := map[model.StorageShareKind]int64{}
	var apps []model.StorageShare
	for _, sh := range snap.Shares {
		if sh.Kind == model.ShareMiniApps {
			// The current account's profiles, and those which are every
			// account's or no one's any more.
			if u.scope == 0 && !sh.Legacy && !sh.Sites && !sh.Gone && sh.Account != u.current {
				continue
			}
			apps = append(apps, sh)
		}
		kinds[sh.Kind] += sh.Bytes
	}
	var total int64
	for _, n := range kinds {
		total += n
	}
	if total == 0 {
		return
	}
	heading(l.T("usage.shared") + " · " + usageSize(l, total))
	order := []model.StorageShareKind{model.ShareMiniApps, model.ShareDecoders, model.ShareEmoji, model.ShareFonts, model.ShareLanguages, model.ShareWallpapers, model.ShareCrashes, model.ShareSettings, model.ShareOther}
	slices.SortStableFunc(order, func(a, b model.StorageShareKind) int { return cmp.Compare(kinds[b], kinds[a]) })
	keys := map[model.StorageShareKind]string{
		model.ShareMiniApps: "usage.share_miniapps", model.ShareDecoders: "usage.share_decoders", model.ShareEmoji: "usage.share_emoji", model.ShareFonts: "usage.share_fonts",
		model.ShareLanguages: "usage.share_languages", model.ShareWallpapers: "usage.share_wallpapers", model.ShareCrashes: "usage.share_crashes",
		model.ShareSettings: "usage.share_settings", model.ShareOther: "usage.share_other",
	}
	for _, kind := range order {
		n := kinds[kind]
		if n == 0 {
			continue
		}
		title, value := l.T(keys[kind]), usageSize(l, n)
		switch kind {
		case model.ShareMiniApps:
			key := "text.expand_quote"
			if u.appsOpen {
				key = "text.collapse_quote"
			}
			add(func(gtx layout.Context) layout.Dimensions {
				return u.legendRow(gtx, &u.apps, surfaceStyle{button: title + ", " + value + ", " + l.T(key)}, nil, title, value, turningArrow(&u.appsTurn, u.appsOpen))
			})
			var rows []layout.Widget
			for i, sh := range apps {
				name := profileName(l, sh)
				if private {
					name = fmt.Sprintf("%s %d", l.T("usage.share_miniapps"), i+1)
				}
				if n := names[sh.Account]; u.scope == 1 && !sh.Legacy && !sh.Sites && n != "" {
					name += " · " + n
				}
				size := usageSize(l, sh.Bytes)
				rows = append(rows, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						if _, ok := u.service.(model.ProfileCleaner); ok {
							if u.profiles[sh] == nil {
								u.profiles[sh] = new(surface)
							}
							return u.legendRow(gtx, u.profiles[sh], surfaceStyle{button: name + ", " + l.T("cleanup.profile")}, nil, name, size, func(gtx layout.Context) layout.Dimensions {
								return iconChevron(gtx, scheme(gtx).SurfaceVariant.OnColor)
							})
						}
						return u.legendRow(gtx, nil, surfaceStyle{}, nil, name, size, nil)
					})
				})
			}
			add(func(gtx layout.Context) layout.Dimensions { return unfolding(gtx, &u.appsUnfold, u.appsOpen, rows) })
		case model.ShareDecoders:
			add(func(gtx layout.Context) layout.Dimensions {
				if u.plainDecoders {
					return u.legendRow(gtx, nil, surfaceStyle{}, nil, title, value, nil)
				}
				return u.legendRow(gtx, &u.decoders, surfaceStyle{button: title + ", " + value}, nil, title, value, func(gtx layout.Context) layout.Dimensions {
					return iconChevron(gtx, scheme(gtx).SurfaceVariant.OnColor)
				})
			})
		default:
			add(func(gtx layout.Context) layout.Dimensions {
				return u.legendRow(gtx, nil, surfaceStyle{}, nil, title, value, nil)
			})
		}
	}
}

// profileName names a Mini App profile: its bot by the name its account's
// cache knows, or by its id; a site by its host; a username with its @.
func profileName(l localization.Catalog, sh model.StorageShare) string {
	if sh.Sites {
		name := l.T("usage.profile_sites")
		switch sh.App {
		case "chromium":
			name += " · Chromium"
		case "firefox":
			name += " · Firefox"
		case "webview2":
			name += " · WebView2"
		}
		return name
	}
	if sh.Gone {
		return l.T("usage.profile_gone") + " · " + sh.Account
	}
	if sh.App == "" {
		return l.T("usage.profile_shared")
	}
	name := sh.Name
	if name == "" {
		if _, err := strconv.ParseInt(sh.App, 10, 64); err == nil {
			name = l.Format("usage.bot", map[string]string{"id": sh.App})
		} else if strings.Contains(sh.App, ".") {
			name = sh.App
		} else {
			name = "@" + sh.App
		}
	}
	if sh.Legacy {
		// A profile of earlier versions, which every account shared.
		name += " · " + l.T("usage.profile_old")
	}
	return name
}

// usageSubtitle is the row of Data and Storage: all the application keeps,
// as the last scan found it.
func (p *settingsPage) usageSubtitle(l localization.Catalog) string {
	if p.usage.footprint > 0 {
		return l.T("usage.usage") + ": " + usageSize(l, p.usage.footprint)
	}
	return l.T("usage.usage")
}
