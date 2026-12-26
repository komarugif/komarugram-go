// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"time"

	"gio-mw/token"
	"gio-mw/widget/scroll"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// journalFilters is kept for the life of a view. An empty set includes
// everything, including event types with no separate chip.
type journalFilters struct {
	list     scroll.List
	chips    []folderChip
	keys     []string
	selected []bool
}

func filtersFor(keys ...string) journalFilters {
	return journalFilters{list: scroll.List{List: layout.List{Axis: layout.Horizontal}}, keys: keys, chips: make([]folderChip, len(keys)), selected: make([]bool, len(keys))}
}

func (f *journalFilters) update(gtx layout.Context) bool {
	changed := false
	for i := range f.chips {
		if f.chips[i].Clicked(gtx) {
			f.selected[i] = !f.selected[i]
			changed = true
		}
	}
	return changed
}

func (f *journalFilters) kinds() []model.JournalKind {
	var kinds []model.JournalKind
	for i, on := range f.selected {
		if !on {
			continue
		}
		switch f.keys[i] {
		case "online":
			kinds = append(kinds, model.JournalOnline)
		case "mentions":
			kinds = append(kinds, model.JournalMention)
		case "added":
			kinds = append(kinds, model.JournalChatNew)
		case "removed":
			kinds = append(kinds, model.JournalChatDeleted)
		case "clears":
			kinds = append(kinds, model.JournalChatCleared)
		case "chat":
			kinds = append(kinds, model.JournalChatNew, model.JournalChatDeleted, model.JournalChatCleared)
		case "edits":
			kinds = append(kinds, model.JournalEdit)
		}
	}
	return kinds
}

// header draws the filters, and the tabs over them when there is row. What
// is under them is the page's to paint.
func (f *journalFilters) header(gtx layout.Context, l localization.Catalog, row *tabRow, active int) layout.Dimensions {
	h := gtx.Dp(searchChipsHeight)
	if row != nil {
		h += gtx.Dp(searchTabsHeight)
	}
	size := image.Pt(gtx.Constraints.Max.X, h)
	layoutFilterHeader(gtx, row, []string{l.T("journal.telegram"), l.T("journal.device")}, active, &f.list, len(f.keys), func(gtx layout.Context, i int) layout.Dimensions {
		return f.chips[i].Layout(gtx, l.T("journal."+f.keys[i]), f.selected[i], 0)
	})
	offset(gtx, image.Pt(0, h-gtx.Dp(1)), func(gtx layout.Context) layout.Dimensions {
		fillRect(gtx, scheme(gtx).OutlineVariant, image.Pt(size.X, gtx.Dp(1)))
		return layout.Dimensions{}
	})
	return layout.Dimensions{Size: size}
}

type journalResult struct {
	events []model.JournalEvent
	err    error
}

// accountJournal is the list of the account's events. What it shows stays
// while it reads: newer events, or those of other filters, take its place
// once they come.
type accountJournal struct {
	source      model.JournalStore
	invalidate  func()
	filters     journalFilters
	list        scroll.List
	loader      loadingIndicator
	cancel      context.CancelFunc
	result      chan journalResult
	revision    uint64
	more, older bool
	// refilter is set while the events of other filters are read, waited
	// since when nothing shown can stand for what is read, and answered once
	// anything was.
	refilter bool
	waited   time.Time
	answered bool
	err      error
	events   []model.JournalEvent
	// shown are the events as the list has them (joinVisits), and rows its
	// rows: an index in shown, a negative one for the date above that event.
	shown   []model.JournalEvent
	rows    []int
	buttons map[int64]*surface
}

func (a *App) openJournal() {
	s, ok := a.store.(model.JournalStore)
	if !ok {
		return
	}
	j := &accountJournal{source: s, invalidate: a.window.Invalidate, filters: filtersFor("online", "mentions", "added", "removed", "clears"), list: scroll.List{List: layout.List{Axis: layout.Vertical}}, buttons: make(map[int64]*surface)}
	a.journal = j
	j.load(false)
}

func (a *App) closeJournal() {
	if j := a.journal; j != nil {
		if j.cancel != nil {
			j.cancel()
		}
		a.journal = nil
	}
}

func (j *accountJournal) load(older bool) {
	if j.cancel != nil {
		j.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	ch := make(chan journalResult, 1)
	j.cancel, j.result, j.older = cancel, ch, older
	q := model.JournalQuery{Kinds: j.filters.kinds()}
	if older {
		q.Before = j.events[len(j.events)-1].Cursor()
	} else {
		j.revision = j.source.JournalRevision(0)
	}
	go func() {
		defer cancel()
		defer crash.Recover("account journal", func(p *crash.Panic) { ch <- journalResult{err: p}; j.invalidate() })
		events, err := j.source.Journal(ctx, q)
		if ctx.Err() != context.Canceled {
			ch <- journalResult{events, err}
			j.invalidate()
		}
	}()
}

func (j *accountJournal) update(gtx layout.Context, a *App) {
	if j.filters.update(gtx) {
		j.refilter, j.waited = true, gtx.Now
		j.load(false)
	}
	for id, b := range j.buttons {
		if !b.Clicked(gtx) {
			continue
		}
		for _, e := range j.shown {
			if firstVisit(e) == id {
				pick := chatPick{ID: e.ChatID}
				if _, ok := chatByID(a.folderDialogs(), e.ChatID); !ok {
					pick.Chat = &model.Chat{ID: e.ChatID, Kind: e.ChatKind, Title: e.Name}
				}
				if e.Message != nil {
					pick.Message = e.Message.Original().Key.MessageID
				}
				a.openFromHere(pick)
				return
			}
		}
	}
	select {
	case r := <-j.result:
		j.take(r)
	default:
	}
	if j.result == nil {
		if j.revision != j.source.JournalRevision(0) {
			j.load(false)
		} else if pos := j.list.Position; j.more && pos.First+2*pos.Count >= len(j.rows) {
			j.load(true)
		}
	}
}

// take puts what was read into the list.
func (j *accountJournal) take(r journalResult) {
	refilter := j.refilter
	j.err, j.result, j.refilter, j.answered = r.err, nil, false, true
	if refilter {
		j.rows, j.events, j.shown = nil, nil, nil
		clear(j.buttons)
		j.list.Position = layout.Position{}
	}
	if r.err != nil {
		// What is shown stays, and is read again after the next event.
		j.more = j.more && !j.older && !refilter
		return
	}
	j.more = len(r.events) == model.JournalPageSize
	// Newer events come over those in view, which stay where they are,
	// unless the list is at its top.
	pos := &j.list.Position
	scrolled := !j.older && (pos.First > 0 || pos.Offset > 0)
	shown, rows := j.shown, j.rows
	if !j.older {
		// Keep already loaded older pages on a refresh.
		if j.more && len(j.events) > 0 {
			last := r.events[len(r.events)-1].Cursor()
			i := slices.IndexFunc(j.events, last.Includes)
			if i >= 0 {
				r.events = append(r.events, j.events[i:]...)
			}
		}
		j.events = nil
	}
	j.events = append(j.events, r.events...)
	j.shown, j.rows = joinVisits(j.events), nil
	at := make(map[int64]int, len(j.shown))
	for i, e := range j.shown {
		if i == 0 || !sameDay(j.shown[i-1].At, e.At) {
			j.rows = append(j.rows, ^i)
		}
		at[e.ID] = len(j.rows)
		j.rows = append(j.rows, i)
	}
	if !scrolled {
		return
	}
	// By the first row in view that is still there: the newest one may have
	// taken another session.
	for i := pos.First; i < len(rows); i++ {
		if rows[i] < 0 {
			continue
		}
		if row, ok := at[shown[rows[i]].ID]; ok {
			pos.First = max(0, row-(i-pos.First))
			return
		}
	}
}

// waiting tells whether the ring shows for what is read into the empty
// list: not for a look for newer events, nor before ringDelay, within which
// the cache answers.
func (j *accountJournal) waiting(gtx layout.Context) bool {
	if j.result == nil || j.answered && !j.refilter {
		return false
	}
	if j.waited.IsZero() {
		j.waited = gtx.Now
	}
	if at := j.waited.Add(ringDelay); gtx.Now.Before(at) {
		gtx.Execute(op.InvalidateCmd{At: at})
		return false
	}
	return true
}

func (j *accountJournal) layout(gtx layout.Context, avatar avatarLayout, l localization.Catalog) layout.Dimensions {
	// The window has no background of its own: unpainted, a page shows the
	// desktop.
	fillRect(gtx, scheme(gtx).SurfaceContainerLow, gtx.Constraints.Max)
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Dp(pageMaxWidth), gtx.Constraints.Max.X)
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return j.filters.header(gtx, l, nil, 0) }),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if len(j.rows) == 0 {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						if j.waiting(gtx) {
							return j.loader.sized(gtx, l, 32)
						}
						if !j.answered {
							return layout.Dimensions{}
						}
						if j.err != nil {
							return pill(gtx, l.T("journal.failed"))
						}
						return pill(gtx, l.T("journal.empty"))
					})
				}
				return j.list.Layout(gtx, len(j.rows), func(gtx layout.Context, i int) layout.Dimensions {
					n := j.rows[i]
					if n < 0 {
						return layout.Inset{Top: 8, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return datePill(gtx, j.shown[^n].At.Local().Format("02.01.2006"))
							})
						})
					}
					return j.row(gtx, avatar, l, j.shown[n])
				})
			}))
	})
}

func (j *accountJournal) row(gtx layout.Context, avatar avatarLayout, l localization.Catalog, e model.JournalEvent) layout.Dimensions {
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(chatRowHeight))
	sc := scheme(gtx)
	summary := e
	summary.Name = ""
	body := l.Journal(summary)
	if e.Kind == model.JournalMention && e.Message != nil {
		sender, text := l.Preview(model.Preview{Sender: e.Message.SenderName, Text: e.Message.Text, Media: e.Message.PreviewMediaKey()}, e.Name, false)
		body = text
		if sender != "" {
			body = sender + ": " + text
		}
	}
	lines := 1
	if len(e.Visits) > 1 {
		lines = 0 // the row is as high as its sessions
	}
	px, x, pad := gtx.Dp(chatAvatarSize), gtx.Dp(chatAvatarInset), gtx.Dp(chatRowPadding)
	left := x + px + pad
	area := gtx
	area.Constraints = layout.Constraints{Max: image.Pt(max(0, size.X-left-pad), gtx.Constraints.Max.Y)}
	record := op.Record(gtx.Ops)
	text := layout.Flex{Axis: layout.Vertical}.Layout(area,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, e.Name, token.TypestyleTitleSmallEmphasized, sc.Surface.OnColor, 1)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, journalRowTime(e), token.TypestyleLabelMedium, sc.SurfaceVariant.OnColor, 1)
				}))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, body, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, lines)
		}))
	words := record.Stop()
	avatarY := (size.Y - px) / 2
	if lines == 0 {
		size.Y = max(size.Y, text.Size.Y+2*pad)
	}
	draw := func(gtx layout.Context) layout.Dimensions {
		offset(gtx, image.Pt(x, avatarY), func(gtx layout.Context) layout.Dimensions {
			return avatar(gtx, e.ChatID, e.ChatKind, e.Name, chatAvatarSize)
		})
		offset(gtx, image.Pt(left, pad), func(gtx layout.Context) layout.Dimensions {
			words.Add(gtx.Ops)
			return text
		})
		return layout.Dimensions{Size: size}
	}
	if e.Kind == model.JournalChatDeleted {
		return draw(gtx)
	}
	id := firstVisit(e)
	b := j.buttons[id]
	if b == nil {
		b = new(surface)
		j.buttons[id] = b
	}
	return b.Layout(gtx, size, surfaceStyle{button: e.Name, content: sc.Surface.OnColor}, draw)
}

func journalRowTime(e model.JournalEvent) string {
	at := e.At
	if e.Kind == model.JournalOnline && !e.Until.IsZero() {
		at = e.Until
	}
	return at.Local().Format("15:04")
}
