// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"image"
	"strings"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/pagevideo"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
)

// emojiCategories are the static sections of the emoji tab, as Telegram
// Desktop's are: a title of the catalog and the icon of the footer's button.
var emojiCategories = [len(emojiSections)]struct {
	title string
	icon  wdk.IconWidget
}{
	{"composer.emoji_category1", iconEmojiPeople},
	{"composer.emoji_category2", iconEmojiNature},
	{"composer.emoji_category3", iconEmojiFood},
	{"composer.emoji_category4", iconEmojiActivity},
	{"composer.emoji_category5", iconEmojiTravel},
	{"composer.emoji_category6", iconEmojiObjects},
	{"composer.emoji_category7", iconEmojiSymbols},
}

// emojiSectionItems returns the emoji of static section i, from 0.
var emojiSectionItems = sync.OnceValue(func() (out [len(emojiSections)][]model.PickerItem) {
	for i, section := range emojiSections {
		for _, e := range strings.Fields(section) {
			out[i] = append(out[i], model.PickerItem{ID: "emoji/" + e, Emoji: e})
		}
	}
	return out
})

type pickerRow struct {
	title    string
	items    []model.PickerItem
	featured *model.PickerPack
	// section is the number, from 1, of the static emoji section the row is
	// of; pack is the id of the pack it is of. Both are 0 for the recent.
	section int
	pack    int64
}

// emojiSectionsShown reports whether the list has the static emoji sections:
// on the emoji tab, unless searching, once the tab has come. While it loads
// they would be shown first, and the recent emoji above them as it arrives.
func (c *messageComposer) emojiSectionsShown() bool {
	return c.tab == model.PickerEmoji && c.query == "" && (!c.loading || c.pageLoaded)
}

// searching reports whether the list waits for what a search finds.
func (c *messageComposer) searching() bool {
	return c.loading || c.query != "" && !c.due.IsZero()
}

// searchedEmoji returns the emoji of the picker found for the query.
func (c *messageComposer) searchedEmoji(l localization.Catalog) []model.PickerItem {
	if lang := string(l.Language()); c.local == nil || c.localQuery != c.query || c.localLanguage != lang {
		c.localQuery, c.localLanguage = c.query, lang
		c.local = searchEmoji(c.query, lang)
		if c.local == nil {
			c.local = []model.PickerItem{}
		}
	}
	return c.local
}

// sectionRow returns the index of the row that starts static section n, from
// 1, or -1.
func sectionRow(rows []pickerRow, n int) int {
	for i, row := range rows {
		if row.section == n {
			return i
		}
	}
	return -1
}

func (c *messageComposer) pickerRows(width, cell int, l localization.Catalog) []pickerRow {
	var rows []pickerRow
	addItems := func(items []model.PickerItem, featured *model.PickerPack, section int, pack int64) {
		columns := max(1, width/max(1, cell))
		for len(items) > 0 {
			n := min(columns, len(items))
			if c.tab == model.PickerGIF {
				n = gifRowCount(items, width, cell)
			}
			rows = append(rows, pickerRow{items: items[:n], featured: featured, section: section, pack: pack})
			items = items[n:]
		}
	}
	add := func(title string, items []model.PickerItem, section int, pack int64) {
		if len(items) == 0 {
			return
		}
		if title != "" {
			rows = append(rows, pickerRow{title: title, section: section, pack: pack})
		}
		addItems(items, nil, section, pack)
	}
	if c.query != "" {
		items := c.page.Items
		if c.tab == model.PickerEmoji {
			// The emoji of the picker are found at once, and Telegram's own
			// come after them.
			items = c.drawn.filter(model.PreferSaved(c.searchedEmoji(l), items))
		}
		add(l.T("composer.results"), items, 0, 0)
		return rows
	}
	if c.tab == model.PickerGIF {
		add("", c.page.Items, 0, 0)
		return rows
	}
	if c.selectedPack == 0 {
		recent := model.PreferSaved(c.recent[c.tab], c.page.Recent)
		if c.hidingPaid {
			recent = model.WithoutPaid(recent)
		}
		add(l.T("composer.recent"), c.drawn.filter(recent), 0, 0)
		if c.emojiSectionsShown() {
			sections := c.drawn.staticSections()
			for i, category := range emojiCategories {
				add(l.T(category.title), sections[i], i+1, 0)
			}
		}
	}
	group := c.showGroupPack()
	if group && (c.selectedPack == 0 || c.selectedPack == groupStickerTab) {
		rows = append(rows, pickerRow{title: l.T("manage_group.groupStickers"), pack: groupStickerTab})
		addItems(c.groupPack.items, nil, 0, groupStickerTab)
	}
	for i := range c.page.Packs {
		pack := &c.page.Packs[i]
		if group && pack.ID == c.groupPack.set.Ref.ID {
			continue
		}
		if c.selectedPack == 0 || c.selectedPack == pack.ID {
			if model.IsSecretDialog(c.chat) && pack.Ref.Type != "" && c.tab == model.PickerStickers {
				rows = append(rows, pickerRow{title: pack.Title, featured: pack, pack: pack.ID})
				addItems(pack.Items, nil, 0, pack.ID)
				continue
			}
			add(pack.Title, pack.Items, 0, pack.ID)
		}
	}
	if len(c.page.Featured) > 0 && (c.selectedPack == 0 || c.selectedFeatured() != nil) {
		if c.selectedPack == 0 {
			rows = append(rows, pickerRow{title: l.T("composer.featured")})
		}
		for i := range c.page.Featured {
			pack := &c.page.Featured[i]
			if group && pack.ID == c.groupPack.set.Ref.ID {
				continue
			}
			if c.selectedPack != 0 && c.selectedPack != pack.ID {
				continue
			}
			rows = append(rows, pickerRow{title: pack.Title, featured: pack, pack: pack.ID})
			addItems(pack.Items, pack, 0, pack.ID)
		}
	}
	return rows
}

// takePickerPage takes a page of the picker that came.
func (c *messageComposer) takePickerPage(r pickerResult) {
	if r.generation != c.generation {
		return
	}
	c.loading = false
	c.pageLoaded = true
	c.pickerErr = r.err
	if r.err != nil {
		return
	}
	if c.hidingPaid {
		r.page = r.page.WithoutPaid()
	}
	if r.append {
		c.page.Items = model.PreferSaved(c.page.Items, r.page.Items)
		c.page.Next = r.page.Next
		return
	}
	if r.refreshed {
		// What was shown of a featured set stays shown.
		keepFeatured(&r.page, c.page)
	}
	c.page = r.page
	c.itemClicks = map[string]*surface{}
	if c.query == "" && !c.featuredLoading {
		if pack := c.selectedFeatured(); pack != nil && !pack.Complete {
			c.loadFeatured(*pack)
		}
	}
}

// takeFeaturedPack takes a featured set that came in full.
func (c *messageComposer) takeFeaturedPack(r featuredPackResult) {
	if r.generation != c.featuredGeneration || r.tab != c.tab || r.id != c.selectedPack {
		return
	}
	c.featuredLoading = false
	c.featuredCancel = nil
	c.pickerErr = r.err
	if r.err != nil {
		return
	}
	if pack := c.selectedFeatured(); pack != nil {
		pack.Items = r.pack.Items
		if c.hidingPaid {
			pack.Items = model.WithoutPaid(pack.Items)
		}
		pack.Title = r.pack.Title
		pack.Ref = r.pack.Ref
		pack.Complete = true
		c.list.Position = layout.Position{}
	}
}

// updatePickerSearch takes what was typed in the picker's search.
func (c *messageComposer) updatePickerSearch(gtx layout.Context) {
	for {
		_, ok := c.search.Update(gtx)
		if !ok {
			break
		}
	}
	q := strings.TrimSpace(c.search.Text())
	if q != c.query {
		c.cancelFeatured()
		c.query = q
		c.due = gtx.Now.Add(300 * time.Millisecond)
		c.generation++
		if c.loadCancel != nil {
			c.loadCancel()
		}
		c.loading = false
		// What the last search found stays until the next one has come,
		// so that the list does not empty and fill as a query is typed.
		c.page.Next = ""
		c.selectedPack = 0
		c.list.Position = layout.Position{}
	}
}

// askPickerDue asks for the page due, once its time came.
func (c *messageComposer) askPickerDue(gtx layout.Context, l localization.Catalog) {
	if !c.pickerOpen || c.due.IsZero() {
		return
	}
	if !gtx.Now.Before(c.due) {
		c.due = time.Time{}
		if c.source != nil {
			c.request(l, false)
		}
	} else {
		gtx.Execute(op.InvalidateCmd{At: c.due})
	}
}

// updatePick is what the composer's update does for a picker alone, one that
// picks for pick: the editor's stickers.
func (c *messageComposer) updatePick(gtx layout.Context, l localization.Catalog) {
	for {
		select {
		case r := <-c.results:
			c.takePickerPage(r)
			continue
		case r := <-c.featuredResults:
			c.takeFeaturedPack(r)
			continue
		case e := <-c.pickerEdits:
			c.itemEdited(e, l)
			continue
		default:
		}
		break
	}
	c.updatePickerSearch(gtx)
	c.askPickerDue(gtx, l)
}

func gifAspect(i model.PickerItem) float32 {
	if m := i.Media.Media; m != nil && m.Width > 0 && m.Height > 0 {
		return max(.5, min(2.5, float32(m.Width)/float32(m.Height)))
	}
	return 1
}
func gifRowCount(items []model.PickerItem, width, target int) int {
	sum := float32(0)
	for n, i := range items {
		sum += gifAspect(i)
		if sum*float32(target) >= float32(width) || n == 3 {
			return n + 1
		}
	}
	return len(items)
}
func gifWidths(items []model.PickerItem, width, gap int) ([]int, int) {
	widths := make([]int, len(items))
	sum := float32(0)
	for _, i := range items {
		sum += gifAspect(i)
	}
	if sum == 0 {
		return widths, 0
	}
	available := max(0, width-gap*(len(items)-1))
	height := max(1, int(float32(available)/sum))
	left := available
	for n, i := range items {
		w := min(left, int(float32(height)*gifAspect(i)))
		if n == len(items)-1 {
			w = left
		}
		widths[n] = w
		left -= w
	}
	return widths, height
}
func (c *messageComposer) choose(gtx layout.Context, item model.PickerItem) {
	c.chooseIn(gtx, c.tab, item)
}

// chooseIn sends a sticker or GIF, or inserts an emoji, chosen from tab's
// items, which a sticker set's dialog shows too. It reports whether it did.
func (c *messageComposer) chooseIn(gtx layout.Context, tab model.PickerTab, item model.PickerItem) bool {
	return c.chooseWith(gtx, tab, item, delivery{})
}

func (c *messageComposer) chooseWith(gtx layout.Context, tab model.PickerTab, item model.PickerItem, choice delivery) bool {
	if c.pick != nil {
		c.pick(item)
		gtx.Execute(op.InvalidateCmd{})
		return true
	}
	d := c.draft(c.chat)
	if d.sending || !c.pickerAllowed(tab) {
		return false
	}
	if tab == model.PickerEmoji {
		d.text, d.entities = insertEmoji(&d.editor, d.entities, item)
		d.pending = nil
		d.err = nil
		if !c.fingerKeepsFocus() {
			// The keyboard of the screen would cover the picker.
			gtx.Execute(key.FocusCmd{Tag: &d.editor})
		}
	} else if choice.when.IsZero() && c.slow.block() {
		gtx.Execute(op.InvalidateCmd{})
		return false
	} else if choice.when.At.IsZero() && c.queue == nil && c.asksConfirmation(tab) {
		// Choosing an explicit date already requires confirmation in the calendar.
		c.sendConfirm.ask(tab, item, choice)
		c.pickerOpen = false
	} else {
		c.submit(c.chat, model.OutgoingMessage{Item: &item, Schedule: choice.when, Silent: choice.silent})
		c.pickerOpen = false
	}
	c.rememberPicked(tab, item)
	gtx.Execute(op.InvalidateCmd{})
	return true
}

// rememberPicked puts item first among the recent ones of tab.
func (c *messageComposer) rememberPicked(tab model.PickerTab, item model.PickerItem) {
	if source, ok := c.source.(model.PickerRecentStore); ok && tab != model.PickerGIF {
		go func() {
			defer crash.Recover("remember picker", nil)
			ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
			defer cancel()
			_ = source.RememberPicker(ctx, tab, item)
		}()
	}
	c.recent[tab] = model.PreferSaved([]model.PickerItem{item}, c.recent[tab])
	if len(c.recent[tab]) > 40 {
		c.recent[tab] = c.recent[tab][:40]
	}
}

func (c *messageComposer) pickerLayout(gtx layout.Context, l localization.Catalog, p *chatPage, animate bool, origin image.Point) layout.Dimensions {
	size := gtx.Constraints.Max
	sc := scheme(gtx)
	defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(16)).Push(gtx.Ops).Pop()
	overlayFill(gtx, p.menuBackdrop(), size, origin, sc.SurfaceContainerHigh, gtx.Dp(16))
	event.Op(gtx.Ops, &c.list)
	// Whether the pointer is over the picker, which one it opened stays for.
	event.Op(gtx.Ops, &c.pickerPointer)
	c.hover.Update(gtx, &c.list.List, &c.strip)
	c.hover.Op(gtx)
	c.preview.Update(gtx)
	tabHeight := min(gtx.Dp(44), size.Y)
	if c.emojiOnly {
		// With the search's own 4 dp, as far from the top as from the sides.
		tabHeight = min(gtx.Dp(6), size.Y)
	}
	searchHeight := min(gtx.Dp(48), max(0, size.Y-tabHeight))
	footer := min(gtx.Dp(48), max(0, size.Y-tabHeight-searchHeight))
	pad := gtx.Dp(10)
	inRect(gtx, image.Rect(0, 0, size.X, tabHeight), func(gtx layout.Context) layout.Dimensions {
		if c.emojiOnly {
			return layout.Dimensions{}
		}
		c.tabs.disabled = func(i int) bool { return !c.pickerAllowed(model.PickerTab(i)) }
		return c.tabs.Layout(gtx, []string{l.T("composer.emoji"), l.T("composer.stickers"), l.T("composer.gif")}, int(c.tab))
	})
	inRect(gtx, image.Rect(pad, tabHeight+gtx.Dp(4), max(pad, size.X-pad), tabHeight+searchHeight-gtx.Dp(4)), func(gtx layout.Context) layout.Dimensions {
		fillRounded(gtx, sc.SurfaceContainerLow, gtx.Constraints.Max, gtx.Dp(16))
		c.searchClear.update(gtx, &c.search)
		area := image.Rectangle{Max: gtx.Constraints.Max}
		dims := layout.Inset{Top: 7, Bottom: 4, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-c.searchClear.room(gtx, &c.search))
			gtx.Constraints.Min.X = min(gtx.Constraints.Min.X, gtx.Constraints.Max.X)
			return flatEditor(gtx, &c.search, l.T("composer.search"))
		})
		c.searchClear.layout(gtx, area, &c.search, l)
		return dims
	})
	body := image.Rect(pad, tabHeight+searchHeight, size.X-pad, max(tabHeight+searchHeight, size.Y-footer))
	// The content of a tab switched to slides in from its side and fades in.
	sliding := func(area image.Rectangle, w layout.Widget) { c.tabs.Slide(gtx, area, w) }
	cell := gtx.Dp(68)
	if c.tab == model.PickerEmoji {
		cell = gtx.Dp(40)
	}
	if c.tab == model.PickerGIF {
		cell = gtx.Dp(100)
	}
	// Emoji the theme's fonts do not draw are left out.
	c.drawn.use(wdk.GetMaterialTheme(gtx))
	c.syncGroupPack(p)
	rows := c.pickerRows(max(0, body.Dx()), cell, l)
	if c.emojiSectionsShown() && c.drawn.asking() {
		gtx.Execute(op.InvalidateCmd{})
	}
	if tile, at, ok := c.preview.Menu(); ok {
		c.openItemMenu(gtx, p, tile, at.Add(body.Min), rows)
	}
	c.itemMenuUpdate(gtx, p, l)
	sliding(body, func(gtx layout.Context) layout.Dimensions {
		if c.searching() && len(rows) == 0 {
			// The first page loads in the middle of the empty picker.
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				n := min(gtx.Dp(48), gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
				gtx.Constraints = layout.Exact(image.Pt(n, n))
				return c.loader.Layout(gtx, l)
			})
		}
		return c.list.Layout(gtx, len(rows)+1, func(gtx layout.Context, n int) layout.Dimensions {
			dims := c.pickerRow(gtx, n, rows, cell, l, p, animate)
			c.preview.row(n, dims.Size.Y)
			return dims
		})
	})
	// Over the rows, to see the pointer held on them.
	offset(gtx, body.Min, func(gtx layout.Context) layout.Dimensions {
		c.preview.area(gtx, body.Size(), &c.list.List, image.Point{})
		return layout.Dimensions{}
	})
	c.pickerFooter(gtx, rows, size, footer, body, cell, l, p, animate)
	c.itemMenuLayout(gtx, l, p, origin)
	return layout.Dimensions{Size: size}
}

// pickerRow lays out row n of the picker's list, the last one what is
// under the items: what loads, a retry, more.
func (c *messageComposer) pickerRow(gtx layout.Context, n int, rows []pickerRow, cell int, l localization.Catalog, p *chatPage, animate bool) layout.Dimensions {
	sc := scheme(gtx)
	if n == len(rows) {
		if c.searching() || c.featuredLoading {
			// More loads under what is shown.
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(56)))
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				n := gtx.Dp(32)
				gtx.Constraints = layout.Exact(image.Pt(n, n))
				return c.loader.Layout(gtx, l)
			})
		}
		if c.pickerErr != nil {
			if c.retry.Clicked(gtx) && c.source != nil {
				if pack := c.selectedFeatured(); pack != nil {
					c.loadFeatured(*pack)
				} else {
					c.request(l, false)
				}
			}
			return textButton(gtx, &c.retry, l.T("composer.retry"))
		}
		if c.page.Next != "" {
			if c.more.Clicked(gtx) && c.source != nil {
				c.request(l, true)
			}
			return textButton(gtx, &c.more, l.T("composer.more"))
		}
		if len(rows) == 0 {
			return label(gtx, l.T("composer.empty"), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 2)
		}
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(8))}
	}
	row := rows[n]
	if len(row.items) == 0 {
		if row.pack == groupStickerTab {
			return c.groupPack.header(gtx, c, p, l)
		}
		if row.featured != nil {
			pack := row.featured
			click := c.packClicks[pack.ID]
			if click == nil {
				click = new(surface)
				c.packClicks[pack.ID] = click
			}
			if click.Clicked(gtx) && c.pick == nil {
				p.stickers.open(p, pack.Ref)
				c.pickerOpen = false
			}
			size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(40))
			style := surfaceStyle{radius: gtx.Dp(8), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor,
				button: l.T("composer.view_pack") + " " + pack.Title}
			return click.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 8, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return label(gtx, pack.Title, token.TypestyleTitleSmall, sc.Surface.OnColor, 1)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return label(gtx, l.T("composer.view_pack"), token.TypestyleLabelMedium, sc.Primary.Color, 1)
							})
						}),
					)
				})
			})
		}
		if row.title == "" {
			return layout.Dimensions{}
		}
		return layout.Inset{Top: 10, Bottom: 6, Left: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, row.title, token.TypestyleLabelLarge, sc.SurfaceVariant.OnColor, 1)
		})
	}
	width := gtx.Constraints.Max.X
	gap := gtx.Dp(4)
	height := cell
	widths := make([]int, len(row.items))
	cols := max(1, width/max(1, cell))
	for i := range widths {
		widths[i] = width / cols
	}
	if c.tab == model.PickerGIF {
		widths, height = gifWidths(row.items, width, gap)
	}
	// A row of GIFs plays with one FFmpeg, as one picture of its tiles,
	// each tile its part of it over its still; one by one where it cannot.
	var rowPicture *image.RGBA
	rowPlays := false
	if c.tab == model.PickerGIF && animate && wdk.AnimationAllowed(gtx, wdk.AnimationGIF) && p.media != nil {
		msgs := make([]model.Message, len(row.items))
		for i, item := range row.items {
			msgs[i] = item.Media
		}
		rowPicture, rowPlays = p.media.GIFRow(msgs, widths, height)
	}
	x, rowX := 0, 0
	for i, item := range row.items {
		key := fmt.Sprintf("%d/%d/%s", c.tab, n, item.ID)
		click := c.itemClicks[key]
		if click == nil {
			click = new(surface)
			c.itemClicks[key] = click
		}
		// A set not added is still sent from, as in Telegram
		// Desktop; its title row opens it. A release that
		// closes the preview of one held chooses nothing.
		if click.Clicked(gtx) && !c.preview.Swallow() {
			c.choose(gtx, item)
		}
		tileWidth := widths[i] - gap
		if c.tab == model.PickerGIF {
			tileWidth = widths[i]
		}
		c.preview.tile(n, image.Rect(x, 0, x+max(0, tileWidth), height), item, c.tab == model.PickerGIF)
		inRect(gtx, image.Rect(x, 0, x+max(0, tileWidth), height), func(gtx layout.Context) layout.Dimensions {
			style := surfaceStyle{radius: gtx.Dp(8), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: pickerItemName(item, c.tab, l)}
			return click.Layout(gtx, gtx.Constraints.Max, style, func(gtx layout.Context) layout.Dimensions {
				if rowPlays {
					dims := c.drawItem(gtx, item, p, chatmedia.HoverPlayback{})
					if rowPicture != nil {
						drawRowTile(gtx, p, rowPicture, rowX)
					}
					return dims
				}
				hovered := click.click.Hovered()
				cheap := hovered && p.media.CheapToPlay(item.Media, gtx.Constraints.Max, c.tab == model.PickerGIF)
				auto := mediaAutoplays(gtx, item.Media, animate)
				hover := mediaHover(gtx, click, auto, !auto && c.hover.Play(gtx, key, hovered, cheap))
				return c.drawItem(gtx, item, p, hover)
			})
		})
		rowX += widths[i]
		x += widths[i]
		if c.tab == model.PickerGIF {
			x += gap
		}
	}
	return layout.Dimensions{Size: image.Pt(width, height+gap)}
}

// pickerFooter lays out the picker's footer of packs, of footer high at the
// bottom of size, under body, the list of cell sized items, and the toast
// over the list.
func (c *messageComposer) pickerFooter(gtx layout.Context, rows []pickerRow, size image.Point, footer int, body image.Rectangle, cell int, l localization.Catalog, p *chatPage, animate bool) {
	sc := scheme(gtx)
	sliding := func(area image.Rectangle, w layout.Widget) { c.tabs.Slide(gtx, area, w) }
	footerArea := image.Rect(0, size.Y-footer, size.X, size.Y)
	inRect(gtx, footerArea, func(gtx layout.Context) layout.Dimensions {
		fillRect(gtx, sc.SurfaceContainerLow, gtx.Constraints.Max)
		return layout.Dimensions{Size: gtx.Constraints.Max}
	})
	sliding(footerArea, func(gtx layout.Context) layout.Dimensions {
		if c.tab == model.PickerGIF {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.T("composer.gif"), token.TypestyleLabelLarge, sc.SurfaceVariant.OnColor, 1)
			})
		}
		// The footer's buttons: the recent, the static emoji sections when
		// the list has them, then the packs.
		type entry struct {
			id       int64
			section  int
			item     model.PickerItem
			featured *model.PickerPack
			// title names the button to accessibility.
			title string
		}
		entries := []entry{{title: l.T("composer.recent")}}
		if c.emojiSectionsShown() {
			for i := range emojiCategories {
				entries = append(entries, entry{section: i + 1, title: l.T(emojiCategories[i].title)})
			}
		}
		group := c.showGroupPack()
		if group {
			entries = append(entries, entry{id: groupStickerTab, title: l.T("manage_group.groupStickers")})
		}
		for i := range c.page.Packs {
			pack := &c.page.Packs[i]
			if group && pack.ID == c.groupPack.set.Ref.ID {
				continue
			}
			e := entry{id: pack.ID, title: pack.Title}
			if len(pack.Items) > 0 {
				e.item = pack.Items[0]
			}
			entries = append(entries, e)
		}
		for i := range c.page.Featured {
			pack := &c.page.Featured[i]
			if group && pack.ID == c.groupPack.set.Ref.ID {
				continue
			}
			e := entry{id: pack.ID, featured: pack, title: pack.Title}
			if len(pack.Items) > 0 {
				e.item = pack.Items[0]
			}
			entries = append(entries, e)
		}
		// What the list shows at its top is the button's that is lit.
		inView := pickerRow{}
		if c.selectedPack == 0 && c.list.Position.First < len(rows) {
			inView = rows[c.list.Position.First]
		}
		dims := c.strip.Layout(gtx, len(entries), func(gtx layout.Context, n int) layout.Dimensions {
			e := entries[n]
			click := c.packClicks[e.id]
			if e.section != 0 {
				click = &c.sectionClicks[e.section]
			} else if click == nil {
				click = new(surface)
				c.packClicks[e.id] = click
			}
			if click.Clicked(gtx) {
				c.cancelFeatured()
				if e.section != 0 {
					// The list keeps all its sections, and goes to this one.
					if c.selectedPack != 0 || c.drawn.asking() {
						c.selectedPack = 0
						c.drawn.askAll()
						rows = c.pickerRows(max(0, body.Dx()), cell, l)
					}
					c.list.Position = layout.Position{First: max(0, sectionRow(rows, e.section))}
				} else {
					c.selectedPack = e.id
					c.list.Position = layout.Position{}
				}
				if c.query != "" {
					c.due = gtx.Now
				}
				c.query = ""
				c.search.SetText("")
				if !c.due.IsZero() || c.page.Next != "" {
					c.due = gtx.Now
				}
				if e.featured != nil && !e.featured.Complete {
					c.loadFeatured(*e.featured)
				}
				gtx.Execute(op.InvalidateCmd{})
			}
			gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(44), footer))
			style := surfaceStyle{radius: gtx.Dp(10), background: sc.SecondaryContainer.Color.SetOpacity(0), content: sc.Surface.OnColor, button: e.title, checkable: true}
			lit := c.selectedPack == e.id && e.section == 0
			switch {
			case e.section != 0:
				lit = c.selectedPack == 0 && inView.section == e.section
			case e.id == 0:
				lit = c.selectedPack == 0 && inView.section == 0 && inView.pack == 0
			case c.selectedPack == 0:
				lit = inView.pack == e.id
			}
			if lit {
				style.background, style.content = sc.SecondaryContainer.Color, sc.SecondaryContainer.OnColor
			}
			style.selected = lit
			return click.Layout(gtx, gtx.Constraints.Max, style, func(gtx layout.Context) layout.Dimensions {
				if e.section != 0 {
					return layout.UniformInset(10).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return emojiCategories[e.section-1].icon(gtx, style.content)
					})
				}
				if e.id == groupStickerTab {
					return layout.UniformInset(8).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						if p.avatar != nil && !p.thread {
							return p.avatar(gtx, c.chat, model.KindGroup, p.title, 28)
						}
						return iconKindGroup(gtx, style.content)
					})
				}
				if n == 0 {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, "◷", token.TypestyleHeadlineSmall, style.content, 1)
					})
				}
				return layout.UniformInset(6).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					hovered := click.click.Hovered()
					cheap := hovered && p.media.CheapToPlay(e.item.Media, gtx.Constraints.Max, c.tab == model.PickerGIF)
					auto := mediaAutoplays(gtx, e.item.Media, animate)
					hover := mediaHover(gtx, click, auto, !auto && c.hover.Play(gtx, pickerStripKey(e.id), hovered, cheap))
					return c.drawItem(gtx, e.item, p, hover)
				})
			})
		})
		dragHorizontalStrip(gtx, size.X, &c.stripDrag, &c.strip, c.invalidate)
		return dims
	})
	if c.pickerErr != nil && c.pickerErr != c.pickerTold {
		c.pickerToast.Show(mediaErrorText(c.pickerErr))
	}
	c.pickerTold = c.pickerErr
	// Over the end of the list, above the footer of packs.
	c.pickerToast.Layout(gtx, image.Rect(0, 0, size.X, size.Y-footer))
}

// pickerShows reports whether the picker's page shows the media of id.
func (c *messageComposer) pickerShows(id string) bool {
	shows := func(items []model.PickerItem) bool {
		for _, item := range items {
			if item.Media.Media != nil && item.Media.Media.ID == id {
				return true
			}
		}
		return false
	}
	if shows(c.groupPack.items) {
		return true
	}
	for _, pack := range c.page.Packs {
		if shows(pack.Items) {
			return true
		}
	}
	for _, pack := range c.page.Featured {
		if shows(pack.Items) {
			return true
		}
	}
	for _, items := range c.recent {
		if shows(items) {
			return true
		}
	}
	return shows(c.page.Items) || shows(c.page.Recent)
}

// pickerStripKey is the hover key of a pack in the picker's strip.
type pickerStripKey int64

// drawRowTile draws a GIF's tile from the picture of its row (GIFRow), in
// which the tile is at x, rounded as drawItem draws a GIF.
func drawRowTile(gtx layout.Context, p *chatPage, row *image.RGBA, x int) {
	if p.images == nil {
		return
	}
	defer clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Max}, gtx.Dp(6)).Push(gtx.Ops).Pop()
	defer op.Offset(image.Pt(-x, 0)).Push(gtx.Ops).Pop()
	p.images.Op(row).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// mediaAutoplays applies the media preferences to automatic playback.
func mediaAutoplays(gtx layout.Context, m model.Message, animate bool) bool {
	return animate && wdk.AnimationAllowed(gtx, mediaAnimationKind(m))
}

func mediaAnimationKind(m model.Message) wdk.AnimationKind {
	switch {
	case m.Kind == model.MessageGIF:
		return wdk.AnimationGIF
	case m.Media != nil && m.Media.MIMEType == "application/x-custom-emoji":
		return wdk.AnimationEmoji
	case m.Kind == model.MessageSticker:
		return wdk.AnimationSticker
	default:
		return 0
	}
}

func mediaHover(gtx layout.Context, target any, autoplay, hovered bool) chatmedia.HoverPlayback {
	if !gtx.Enabled() {
		target, hovered = nil, false
	}
	return chatmedia.HoverPlayback{Target: target, Autoplay: autoplay, Hovered: hovered}
}

func (c *messageComposer) drawItem(gtx layout.Context, item model.PickerItem, p *chatPage, hover chatmedia.HoverPlayback) layout.Dimensions {
	size := gtx.Constraints.Max
	if item.Media.Media != nil && p.media != nil {
		status := p.media.StatusHover(item.Media, size, c.tab == model.PickerGIF, hover)
		im := status.Frame
		if im == nil {
			im = status.Preview
		}
		if im != nil && p.images != nil {
			// An emoji of the text's color is drawn in the text's.
			if item.Media.Media.TextColor {
				im = p.images.Colored(im, scheme(gtx).Surface.OnColor.AsNRGBA())
			}
			defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(6)).Push(gtx.Ops).Pop()
			fit := widget.Contain
			if c.tab == model.PickerGIF {
				fit = widget.Cover
			}
			dims := widget.Image{Src: p.images.Op(im), Fit: fit}.Layout(gtx)
			status.Hole.Draw(gtx, size, pagevideo.Style{Contain: fit == widget.Contain})
			return dims
		}
	}
	if c.tab == model.PickerGIF {
		// A large GIF has no thumbnail and shows nothing until played.
		fillRounded(gtx, scheme(gtx).SurfaceContainerHighest, size, gtx.Dp(6))
		return layout.Dimensions{Size: size}
	}
	txt := item.Emoji
	if txt == "" {
		txt = "·"
	}
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		// An emoji the fonts cannot draw as one glyph is wider than its
		// cell; it shrinks to fit rather than being cut to an ellipsis.
		cell := gtx.Constraints.Max
		gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, cell.Y)}
		macro := op.Record(gtx.Ops)
		dims := label(gtx, txt, token.TypestyleHeadlineSmall, scheme(gtx).Surface.OnColor, 1)
		call := macro.Stop()
		if dims.Size.X <= cell.X {
			call.Add(gtx.Ops)
			return dims
		}
		scale := float32(cell.X) / float32(dims.Size.X)
		defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(scale, scale))).Push(gtx.Ops).Pop()
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: image.Pt(cell.X, int(float32(dims.Size.Y)*scale+.5))}
	})
}

// pickerItemName names an item of the picker to accessibility: its emoji,
// or, for a GIF or a sticker without one, what it is.
func pickerItemName(item model.PickerItem, tab model.PickerTab, l localization.Catalog) string {
	if item.Emoji != "" {
		return item.Emoji
	}
	if tab == model.PickerGIF {
		return l.T("history.gif")
	}
	return l.T("history.sticker")
}
