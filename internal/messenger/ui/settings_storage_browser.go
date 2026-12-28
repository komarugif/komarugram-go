// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"slices"
	"strings"

	"gio-mw/token"

	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/pkg/resample"
)

const (
	storagePageSize  = 12
	storageRowHeight = unit.Dp(62)
)

type storageBrowser struct {
	tabs              tabRow
	kinds             []model.StorageTab
	active            int
	prev, next, clear surface
	marks             [storagePageSize]selectionControl
	selected          map[model.StorageKey]*model.StorageItem
	bytes             int64
	cancel            context.CancelFunc
	pending           chan storageFilePage
	// page is the page shown, the one before while the next is read: start
	// is the one asked for. The card keeps its height meanwhile, for the
	// place scrolled to not to move.
	page  storageFilePage
	start int
}
type storageFilePage struct {
	list  []*model.StorageItem
	start int
	rows  []storageRow
}
type storageRow struct {
	item       *model.StorageItem
	name       string
	preview    paint.ImageOp
	hasPreview bool
}

func (b *storageBrowser) stop() {
	if b.cancel != nil {
		b.cancel()
	}
}
func (u *usageView) resetBrowser() {
	b := &u.browser
	b.stop()
	*b = storageBrowser{selected: map[model.StorageKey]*model.StorageItem{}}
	if u.detail == nil && len(u.chats) > 0 {
		b.kinds = append(b.kinds, model.TabChats)
	}
	if _, ok := u.service.(model.StorageBrowser); !ok {
		return
	}
	for _, tab := range []model.StorageTab{model.TabMedia, model.TabFiles, model.TabMusic} {
		for _, k := range u.categories {
			if k.Tab() == tab {
				b.kinds = append(b.kinds, tab)
				break
			}
		}
	}
	if b.browsing() {
		u.loadPage(0, nil)
	}
}

// browserState is what a refresh keeps of the browser: the tab open and the
// page of it.
type browserState struct {
	tab   model.StorageTab
	tabs  tabRow
	page  storageFilePage
	start int
	shown bool
}

func (b *storageBrowser) state() browserState {
	if len(b.kinds) == 0 {
		return browserState{}
	}
	return browserState{tab: b.kinds[b.active], tabs: b.tabs, page: b.page, start: b.start, shown: true}
}

// restore opens the tab and the page of s again, read anew.
func (u *usageView) restoreBrowser(s browserState) {
	b := &u.browser
	i := slices.Index(b.kinds, s.tab)
	if !s.shown || i < 0 {
		return
	}
	b.active, b.tabs = i, s.tabs
	if b.browsing() {
		b.page = s.page
		u.loadPage(s.start, nil)
	}
}

// total is how many media the open tab has.
func (u *usageView) tabTotal() int {
	b := &u.browser
	if b.page.list != nil {
		return len(b.page.list)
	}
	var n int64
	for k, a := range u.summary().Categories {
		if model.StorageCategory(k).Tab() == b.kinds[b.active] {
			n += a.Count
		}
	}
	return int(n)
}

func (b *storageBrowser) browsing() bool {
	return len(b.kinds) > 0 && b.kinds[b.active] != model.TabChats
}

func (b *storageBrowser) labels(l localization.Catalog) []string {
	keys := [...]string{"search.chats", "usage.media", "usage.files", "usage.music"}
	var labels []string
	for _, tab := range b.kinds {
		labels = append(labels, l.T(keys[tab]))
	}
	return labels
}

// Decode only bounded local stills, off the frame. Never send a missing
// thumbnail through the chat loader, which can download the original.
func storagePreview(data []byte) image.Image {
	if len(data) == 0 || len(data) > 512<<10 {
		return nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 || cfg.Width*cfg.Height > 4<<20 {
		return nil
	}
	im, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	size := resample.Fit(cfg.Width, cfg.Height, image.Pt(144, 144), false)
	return resample.Resize(im, size.X, size.Y)
}
func (u *usageView) loadPage(start int, list []*model.StorageItem) {
	b := &u.browser
	b.stop()
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan storageFilePage, 1)
	b.cancel, b.pending = cancel, ch
	b.start = start
	snap, current, all, chat, tab := u.snap, u.current, u.scope == 1, u.detail, b.kinds[b.active]
	service := u.service.(model.StorageBrowser)
	invalidate := u.invalidate
	go func() {
		if invalidate != nil {
			defer invalidate()
		}
		defer crash.Recover("storage page", func(*crash.Panic) { ch <- storageFilePage{} })
		if list == nil {
			list = snap.StorageList(ctx, tab, current, all, chat)
		}
		if ctx.Err() != nil {
			return
		}
		if start >= len(list) {
			// Cleared meanwhile: the last page there is.
			start = max(0, (len(list)-1)/storagePageSize*storagePageSize)
		}
		page := storageFilePage{list: list, start: start}
		var keys []model.StorageKey
		for _, item := range list[start:min(len(list), start+storagePageSize)] {
			keys = append(keys, item.Key)
		}
		details := service.StorageDetails(ctx, keys)
		for _, key := range keys {
			if ctx.Err() != nil {
				return
			}
			d := details[key]
			row := storageRow{item: list[start+len(page.rows)], name: strings.TrimSpace(d.Name)}
			if im := storagePreview(d.Preview); im != nil {
				row.preview = paint.NewImageOp(im)
				row.hasPreview = true
			}
			page.rows = append(page.rows, row)
		}
		ch <- page
	}()
}

func (p *settingsPage) updateBrowser(gtx layout.Context, l localization.Catalog) bool {
	u := &p.usage
	b := &u.browser
	if i, ok := b.tabs.Clicked(gtx, b.active, len(b.kinds)); ok {
		b.stop()
		b.pending = nil
		b.page = storageFilePage{}
		b.active = i
		if b.browsing() {
			u.loadPage(0, nil)
		}
		return true
	}
	if !b.browsing() {
		return false
	}
	select {
	case page := <-b.pending:
		b.page, b.start = page, page.start
		b.marks = [storagePageSize]selectionControl{}
		b.pending = nil
		b.stop()
	default:
	}
	if b.clear.Clicked(gtx) && len(b.selected) > 0 && u.pending == nil {
		p.askFileCleanup(l)
		return true
	}
	page := b.page
	// From the page asked for, for clicks quicker than the pages are read.
	if b.prev.Clicked(gtx) && b.start > 0 {
		u.loadPage(b.start-storagePageSize, page.list)
		return true
	}
	if b.next.Clicked(gtx) && b.start+storagePageSize < len(page.list) {
		u.loadPage(b.start+storagePageSize, page.list)
		return true
	}
	for i, row := range page.rows {
		if b.marks[i].Clicked(gtx) {
			item := row.item
			if b.selected[item.Key] != nil {
				delete(b.selected, item.Key)
				b.bytes -= item.Bytes
			} else {
				b.selected[item.Key] = item
				b.bytes += item.Bytes
			}
		}
	}
	return true
}

func (b *storageBrowser) paging(gtx layout.Context, l localization.Catalog, total int) layout.Dimensions {
	return layout.Flex{Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if b.start == 0 {
				gtx = gtx.Disabled()
			}
			return textButton(gtx, &b.prev, l.T("usage.prev"))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, fmt.Sprintf("%d / %d", b.start/storagePageSize+1, (total+storagePageSize-1)/storagePageSize), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 1)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if b.start+storagePageSize >= total || b.page.list == nil {
				gtx = gtx.Disabled()
			}
			return textButton(gtx, &b.next, l.T("usage.next"))
		}))
}

func (u *usageView) layoutFiles(l localization.Catalog, names map[string]string, private bool, add func(layout.Widget)) {
	b := &u.browser
	if len(b.selected) > 0 {
		add(func(gtx layout.Context) layout.Dimensions {
			if u.pending != nil {
				gtx = gtx.Disabled()
			}
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return textButton(gtx, &b.clear, fmt.Sprintf("%s (%d) · %s", l.T("cleanup.confirm"), len(b.selected), settingrules.UsageSize(l, b.bytes)))
			})
		})
	}
	total := u.tabTotal()
	paged := total > storagePageSize
	if b.pending == nil && len(b.page.rows) == 0 {
		add(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("usage.failure"), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 2)
		})
		return
	}
	if paged {
		add(func(gtx layout.Context) layout.Dimensions { return b.paging(gtx, l, total) })
	}
	// The rows not there, of a last page or of one not read yet, keep their
	// place: the card is as high for every page.
	missing := min(total, storagePageSize) - len(b.page.rows)
	if paged {
		missing = storagePageSize - len(b.page.rows)
	}
	defer func() {
		if missing <= 0 {
			return
		}
		add(func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, missing*gtx.Dp(storageRowHeight))}
		})
	}()
	for i, row := range b.page.rows {
		item := row.item
		title := row.name
		if private || title == "" {
			title = fmt.Sprintf("%s · %d", l.T(settingrules.UsageKeys[item.Category]), b.page.start+i+1)
		}
		sub := settingrules.UsageSize(l, item.Bytes)
		if item.Protected {
			sub += " · " + l.T("usage.protected")
		}
		if len(item.Chats) > 1 {
			sub += fmt.Sprintf(" · %s %d", l.T("search.chats"), len(item.Chats))
		}
		if u.scope == 1 {
			sub += " · " + names[item.Key.Account]
		}
		add(func(gtx layout.Context) layout.Dimensions {
			picked := b.selected[item.Key] != nil
			mark := &b.marks[i]
			sc := scheme(gtx)
			size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(storageRowHeight))
			style := surfaceStyle{radius: gtx.Dp(12), content: sc.Surface.OnColor, button: title + ", " + sub, role: semantic.CheckBox, checkable: true, selected: picked}
			return mark.surface.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(size)
				return layout.Inset{Left: 10, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							side := gtx.Dp(42)
							gtx.Constraints = layout.Exact(image.Pt(side, side))
							if !private && row.hasPreview {
								defer clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Max}, gtx.Dp(8)).Push(gtx.Ops).Pop()
								return widget.Image{Src: row.preview, Fit: widget.Cover}.Layout(gtx)
							}
							icon := iconFileRow
							switch item.Category.Tab() {
							case model.TabMusic:
								icon = iconMusic
							case model.TabMedia:
								icon = iconAttachPhoto
							}
							return layout.UniformInset(9).Layout(gtx, func(gtx layout.Context) layout.Dimensions { return icon(gtx, sc.Primary.Color) })
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							// The text takes its own height, for the row to
							// center it: the row's own put it at the top.
							gtx.Constraints.Min.Y = 0
							return layout.Inset{Left: 12, Right: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return label(gtx, title, token.TypestyleBodyLarge, sc.Surface.OnColor, 1)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return label(gtx, sub, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
									}))
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return mark.mark(gtx, picked) }))
				})
			})
		})
	}
}
