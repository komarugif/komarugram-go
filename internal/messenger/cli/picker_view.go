// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"fmt"
	"image"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/terminal"
)

const (
	// pickerWidth is the columns of the picker's content: five stickers.
	pickerWidth = 46
	// pickerHeight is the most rows of one over the chat.
	pickerHeight = 26
	// gifRows is about how high a row of GIFs is, as they fill the width.
	gifRows, leastGIF, mostGIF = 5, 3, 7
)

// The cells of what the picker shows: of an ordinary emoji with what is about
// it, and of the pictures.
var (
	pickerEmoji   = image.Pt(4, 1)
	pickerCustom  = image.Pt(4, 2)
	pickerSticker = image.Pt(8, 4)
	pickerCover   = image.Pt(4, 2)
)

// docksPicker reports whether the picker has room for a column in a terminal of
// w columns: the chat between it and the list of chats is never the narrowest
// of the three.
func (a *App) docksPicker(w int) bool {
	list := listWidth(w)
	return w >= bothWidth && w-list-1-(pickerWidth+1) >= max(list, pickerWidth)
}

// tile is an item where it is in the list, in cells from its start.
type tile struct {
	item  model.PickerItem
	at    image.Rectangle
	group int
}

// pickerList is the list laid out, for a width and a version of the picker.
type pickerList struct {
	width, version int
	pixels, joins  bool
	language       string
	groups         []pickerGroup
	// titles are the rows of the groups' titles, or of their first tiles, and
	// height that of all.
	titles []int
	tiles  []tile
	height int
}

// pickerView draws the picker, and takes its keys.
type pickerView struct {
	*tview.Box
	a     *App
	frame *tview.Box
	list  pickerList
	// tabs, body and ribbon are where they are in the frame drawn, and ribbonAt
	// the group each cover is of.
	tabs     []image.Rectangle
	body     image.Rectangle
	ribbon   []image.Rectangle
	ribbonAt []int
}

func newPickerView(a *App) *pickerView {
	p := &pickerView{Box: tview.NewBox(), a: a, frame: tview.NewBox().SetBorder(true)}
	a.picker.field = tview.NewInputField().SetLabel("/ ").SetLabelStyle(bold).SetFieldStyle(plain.Underline(true)).SetPlaceholderStyle(dim)
	a.picker.field.SetChangedFunc(func(text string) {
		if a.picker.open {
			a.searchPicker(text)
		}
	})
	a.picker.field.SetInputCapture(p.key)
	return p
}

// lay lays the list out in w cells, unless it is as it was.
func (p *pickerView) lay(w int, l localization.Catalog) *pickerList {
	s, list := &p.a.picker, &p.list
	pixels := p.a.pictures.canvas != nil
	joins := p.a.graphics
	if list.width == w && list.version == s.version && list.pixels == pixels && list.joins == joins && list.language == string(l.Language()) {
		return list
	}
	*list = pickerList{width: w, version: s.version, pixels: pixels, joins: joins, language: string(l.Language()), groups: s.groups(l, joins)}
	y := 0
	for i, g := range list.groups {
		list.titles = append(list.titles, y)
		if g.title != "" {
			y++
		}
		if s.tab == model.PickerGIF {
			y = p.layGIFs(i, g.items, y, w)
			continue
		}
		// The pictures have a cell between them, for the frame of the one chosen.
		box, pitch, edge := pickerEmoji, pickerEmoji, 0
		if g.large && (pixels || s.tab == model.PickerStickers) {
			box, edge = pickerSticker, 1
			if s.tab == model.PickerEmoji {
				box = pickerCustom
			}
			pitch = box.Add(image.Pt(1, 1))
		}
		columns := max((w-edge)/pitch.X, 1)
		for n, item := range g.items {
			at := image.Pt(n%columns*pitch.X+edge, y+n/columns*pitch.Y+edge)
			list.tiles = append(list.tiles, tile{item, image.Rectangle{Min: at, Max: at.Add(box)}, i})
		}
		y += (len(g.items)+columns-1)/columns*pitch.Y + edge
	}
	list.height = y
	return list
}

// layGIFs lays a row of GIFs after another from y on, each as wide as it is, for
// them to fill w cells.
func (p *pickerView) layGIFs(group int, items []model.PickerItem, y, w int) int {
	shape := p.a.pictures.cellShape()
	wide := func(item model.PickerItem) float64 {
		aspect := 1.0
		if m := item.Media.Media; m != nil && m.Width > 0 && m.Height > 0 {
			aspect = max(0.5, min(2.5, float64(m.Width)/float64(m.Height)))
		}
		return aspect / shape
	}
	for len(items) > 0 {
		n, sum := 0, 0.0
		for n < len(items) && n < 4 && (n == 0 || sum*gifRows < float64(w)) {
			sum += wide(items[n])
			n++
		}
		room := w - 1 - n
		h, full := gifRows, sum*gifRows >= float64(w) || n == 4
		if full {
			h = max(min(int(float64(room)/sum+0.5), mostGIF), leastGIF)
		}
		x := 1
		for i, item := range items[:n] {
			columns := int(wide(item)*float64(h) + 0.5)
			if full {
				// They fill the row, the last with what rounding left.
				if columns = int(wide(item) / sum * float64(room)); i == n-1 {
					columns = w - 1 - x
				}
			}
			columns = max(min(columns, w-1-x), 1)
			at := image.Pt(x, y+1)
			p.list.tiles = append(p.list.tiles, tile{item, image.Rectangle{Min: at, Max: at.Add(image.Pt(columns, h))}, group})
			x += columns + 1
		}
		items = items[n:]
		y += h + 1
	}
	return y + 1
}

// name tells a tile from the others, whatever comes before it.
func (l *pickerList) name(i int) string {
	return l.groups[l.tiles[i].group].title + "\n" + l.tiles[i].item.ID
}

// settle finds the tile chosen, where the list changed.
func (p *pickerView) settle(l localization.Catalog) {
	s, list := &p.a.picker, p.lay(p.width(), l)
	if s.id != "" && (s.at >= len(list.tiles) || list.name(s.at) != s.id) {
		if i := slices.IndexFunc(list.tiles, func(t tile) bool { return list.groups[t.group].title+"\n"+t.item.ID == s.id }); i >= 0 {
			s.at = i
		}
	}
	p.choose(s.at)
}

// choose chooses tile i, or the nearest there is.
func (p *pickerView) choose(i int) {
	s := &p.a.picker
	s.at, s.id = max(min(i, len(p.list.tiles)-1), 0), ""
	if s.at < len(p.list.tiles) {
		s.id = p.list.name(s.at)
	}
}

// chosen is the tile chosen, false for none.
func (p *pickerView) chosen() (tile, bool) {
	if i := p.a.picker.at; p.a.picker.open && i < len(p.list.tiles) {
		return p.list.tiles[i], true
	}
	return tile{}, false
}

// width is the columns of the content.
func (p *pickerView) width() int {
	if p.a.picker.docked {
		return pickerWidth
	}
	_, _, w, _ := p.GetRect()
	return max(min(pickerWidth, w-2), 1)
}

// climb chooses the tile over or under the one chosen, so many rows on: that of
// the row with its middle the nearest.
func (p *pickerView) climb(rows int) {
	dir := 1
	if rows < 0 {
		dir, rows = -1, -rows
	}
	tiles := p.list.tiles
	middle := func(t tile) int { return t.at.Min.X + t.at.Max.X }
	i := p.a.picker.at
	if i >= len(tiles) {
		return
	}
	x := middle(tiles[i])
	for ; rows > 0; rows-- {
		next := i
		for next >= 0 && next < len(tiles) && tiles[next].at.Min.Y == tiles[i].at.Min.Y {
			next += dir
		}
		if next < 0 || next >= len(tiles) {
			break
		}
		best, row := next, tiles[next].at.Min.Y
		for ; next >= 0 && next < len(tiles) && tiles[next].at.Min.Y == row; next += dir {
			if near := middle(tiles[next]) - x; max(near, -near) < max(middle(tiles[best])-x, x-middle(tiles[best])) {
				best = next
			}
		}
		i = best
	}
	p.choose(i)
}

// jump chooses the first tile of the group so many on, and shows it from its
// title.
func (p *pickerView) jump(group int) {
	list := &p.list
	if group < 0 || group >= len(list.groups) {
		return
	}
	if i := slices.IndexFunc(list.tiles, func(t tile) bool { return t.group == group }); i >= 0 {
		p.choose(i)
		p.a.picker.top = list.titles[group]
		if id := list.groups[group].id; list.groups[group].ref != nil {
			p.a.fillSet(id)
		}
	}
}

// key takes the keys that are not of the search.
func (p *pickerView) key(k *tcell.EventKey) *tcell.EventKey {
	a, s := p.a, &p.a.picker
	p.settle(a.catalog())
	group := 0
	if t, ok := p.chosen(); ok {
		group = t.group
	}
	ctrl := k.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) != 0
	switch k.Key() {
	case tcell.KeyEscape:
		a.closePicker()
	case tcell.KeyTab:
		p.turn(1)
	case tcell.KeyBacktab:
		p.turn(-1)
	case tcell.KeyLeft:
		if ctrl {
			p.jump(group - 1)
		} else {
			p.choose(s.at - 1)
		}
	case tcell.KeyRight:
		if ctrl {
			p.jump(group + 1)
		} else {
			p.choose(s.at + 1)
		}
	case tcell.KeyUp:
		p.climb(-1)
	case tcell.KeyDown:
		p.climb(1)
	case tcell.KeyPgUp:
		p.climb(-p.pageRows())
	case tcell.KeyPgDn:
		p.climb(p.pageRows())
	case tcell.KeyHome:
		p.choose(0)
	case tcell.KeyEnd:
		p.choose(len(p.list.tiles) - 1)
	case tcell.KeyEnter:
		if t, ok := p.chosen(); ok {
			a.choosePicked(t.item)
		}
	default:
		return k
	}
	return nil
}

// pageRows is how many rows of tiles the picker shows about the one chosen.
func (p *pickerView) pageRows() int {
	if t, ok := p.chosen(); ok {
		return max(p.body.Dy()/(t.at.Dy()+1), 1)
	}
	return 1
}

// turn shows the tab so many on.
func (p *pickerView) turn(by int) {
	p.a.turnPicker(model.PickerTab((int(p.a.picker.tab) + by + 3) % 3))
}

// mouse takes a click on a tab, a tile, a title or a cover, and the wheel, which
// goes along the rows.
func (p *pickerView) mouse(x, y int, click bool, wheel int) {
	at, s := image.Pt(x, y), &p.a.picker
	s.keys, p.a.inChat = true, true
	p.settle(p.a.catalog())
	under := func(areas []image.Rectangle) int {
		return slices.IndexFunc(areas, func(r image.Rectangle) bool { return at.In(r) })
	}
	if wheel != 0 {
		if i := under(p.ribbon); i >= 0 {
			if t, ok := p.chosen(); ok {
				p.jump(t.group + wheel)
			}
			return
		}
		p.climb(wheel)
		return
	}
	if !click {
		return
	}
	if i := under(p.tabs); i >= 0 {
		p.a.turnPicker(model.PickerTab(i))
		return
	}
	if i := under(p.ribbon); i >= 0 {
		p.jump(p.ribbonAt[i])
		return
	}
	if !at.In(p.body) {
		return
	}
	in := at.Sub(p.body.Min).Add(image.Pt(0, s.top))
	if i := slices.IndexFunc(p.list.tiles, func(t tile) bool { return in.In(t.at) }); i >= 0 {
		p.choose(i)
		p.a.choosePicked(p.list.tiles[i].item)
		return
	}
	for i, g := range p.list.groups {
		if g.ref != nil && p.list.titles[i] == in.Y {
			p.a.openSet(*g.ref, "")
			return
		}
	}
}

// has reports whether the picker is at x, y.
func (p *pickerView) has(x, y int) bool {
	if p.a.picker.docked {
		return p.InRect(x, y)
	}
	return p.frame.InRect(x, y)
}

// playing is the item that plays in the picker, "" for none: the one chosen, of
// those that are pictures, while the keys go to it.
func (p *pickerView) playing() string {
	if t, ok := p.chosen(); ok && p.a.picker.keys && p.list.groups[t.group].large && t.at.Size() != pickerEmoji {
		return t.item.ID
	}
	return ""
}

func (p *pickerView) Draw(screen tcell.Screen) {
	a, s := p.a, &p.a.picker
	x, y, w, h := p.GetRect()
	p.tabs, p.ribbon, p.ribbonAt, p.body = p.tabs[:0], p.ribbon[:0], p.ribbonAt[:0], image.Rectangle{}
	if !s.open || a.chat == nil || a.session == nil || w < 12 || h < 7 {
		return
	}
	l := a.catalog()
	if !s.docked {
		// Over the end of the chat, at its right, as over the button of the
		// windows.
		width, height := p.width()+2, min(h, pickerHeight)
		x, y, w, h = x+w-width, y+h-height, width, height
		p.frame.SetRect(x, y, w, h)
		p.frame.Draw(screen)
		x, y, w, h = x+1, y+1, w-2, h-2
	} else {
		for row := range h {
			put(screen, x, y+row, w, nil, plain)
		}
	}
	p.settle(l)
	list := &p.list

	column := x
	for i, key := range []string{"composer.emoji", "composer.stickers", "composer.gif"} {
		style := dim
		if i == int(s.tab) {
			style = accent.Bold(true)
		}
		text := " " + l.T(key) + " "
		width := min(terminal.Width(text), max(x+w-column, 0))
		put(screen, column, y, width, styled(text, style), plain)
		p.tabs = append(p.tabs, image.Rect(column, y, column+width, y+1))
		column += width
	}
	s.field.SetPlaceholder(l.T("composer.search"))
	s.field.SetRect(x+1, y+1, w-2, 1)
	s.field.Draw(screen)

	// The ribbon has a row over its covers, which tells the one in sight.
	ribbon := 0
	if s.tab != model.PickerGIF && s.query == "" && len(list.groups) > 0 {
		if ribbon = 2; list.pixels {
			ribbon = 1 + pickerCover.Y
		}
	}
	p.body = image.Rect(x, y+2, x+w, y+h-ribbon)
	if p.body.Dy() < 1 {
		return
	}
	p.drawTiles(screen, l)
	if ribbon > 0 {
		p.drawRibbon(screen, image.Rect(x, y+h-ribbon, x+w, y+h))
	}
}

// drawTiles draws the part of the list in sight.
func (p *pickerView) drawTiles(screen tcell.Screen, l localization.Catalog) {
	a, s, list, body := p.a, &p.a.picker, &p.list, p.body
	tell := func(y int, text string, style tcell.Style) int {
		for _, row := range terminal.Wrap(text, body.Dx()-2) {
			if y < body.Max.Y {
				put(screen, body.Min.X, y, body.Dx(), styled(" "+row, style), plain)
			}
			y++
		}
		return y
	}
	// under is what is told at the end of the list.
	under, style := "", dim
	switch {
	case !a.allows(s.tab):
		tell(body.Min.Y, l.SendRestriction(model.SendPermissionsOf(a.session.Store, a.chat.chat.ID), model.PickerSendKind(s.tab)), dim)
		return
	case s.loading:
		under = l.T("composer.loading")
	case s.err != nil:
		under, style = terminal.CleanLine(settingrules.ErrorText(s.err))+" · Ctrl+R — "+l.T("composer.retry"), failure
	case len(list.tiles) == 0:
		under = l.T("composer.empty")
	}
	if len(list.tiles) == 0 {
		tell(body.Min.Y, under, style)
		return
	}
	height := list.height
	if under != "" {
		height += len(terminal.Wrap(under, body.Dx()-2))
	}
	// The one chosen is in sight, with its frame, and with the title over the
	// first ones.
	chosen := list.tiles[s.at]
	first, last := chosen.at.Min.Y-1, chosen.at.Max.Y+1
	if chosen.at.Size() == pickerEmoji {
		first, last = chosen.at.Min.Y, chosen.at.Max.Y
	}
	if title := list.titles[chosen.group]; chosen.at.Min.Y-title <= 2 {
		first = title
	}
	s.top = max(min(s.top, first), last-body.Dy())
	s.top = max(min(s.top, height-body.Dy()), 0)

	clip := &clipped{Screen: screen, area: body}
	origin := body.Min.Sub(image.Pt(0, s.top))
	for i, y := range list.titles {
		if g := list.groups[i]; g.title != "" && y >= s.top && y < s.top+body.Dy() {
			put(screen, body.Min.X, origin.Y+y, body.Dx(), styled(" "+terminal.Cut(terminal.CleanLine(g.title), body.Dx()-2), bold), plain)
		}
	}
	// The tiles go down the list.
	from, _ := slices.BinarySearchFunc(list.tiles, s.top, func(t tile, y int) int { return t.at.Max.Y - y - 1 })
	for i := from; i < len(list.tiles); i++ {
		t := list.tiles[i]
		if t.at.Min.Y > s.top+body.Dy() {
			break
		}
		at := t.at.Add(origin)
		if t.at.Size() == pickerEmoji {
			p.drawEmoji(clip, t.item, at, i == s.at)
			continue
		}
		p.drawPicture(clip, t.item, at, i == s.at)
		if g := list.groups[t.group]; g.ref != nil && i == s.at {
			a.fillSet(g.id)
		}
	}
	if under != "" {
		if y := origin.Y + list.height; y < body.Max.Y {
			tell(y, under, style)
		}
	}
	if s.page.Next != "" && !s.loading && s.err == nil && s.top+2*body.Dy() >= list.height {
		// The next page is asked for before its place is in sight.
		a.later(func() {
			if s.open && s.page.Next != "" {
				a.fillPicker(true)
			}
		})
		s.loading = true
	}
}

// drawEmoji draws an emoji as large as in a text: a custom one stands still
// unless it is chosen.
func (p *pickerView) drawEmoji(screen tcell.Screen, item model.PickerItem, at image.Rectangle, chosen bool) {
	a := p.a
	words := terminal.CleanLine(item.Emoji)
	cells := styled(words, plain)
	if strings.HasSuffix(words, keycap) {
		// It takes a cell by Unicode and two in Konsole, where the rest of the
		// row moved by one: here the digit alone has it.
		cells = styled(words[:1]+" ", inverse)
	}
	if item.Custom && a.drawsEmoji() {
		one := a.emojiPicture(item.DocumentID, false)
		if chosen && a.picker.keys {
			one = a.emoji(item.DocumentID)
		}
		cells = emojiCell(emojiAt{id: item.DocumentID, words: words}, plain, one)
	}
	put(screen, at.Min.X+1, at.Min.Y, emojiCells.X, cells, plain)
	if chosen {
		put(screen, at.Min.X, at.Min.Y, 1, styled("[", accent.Bold(true)), plain)
		put(screen, at.Max.X-1, at.Min.Y, 1, styled("]", accent.Bold(true)), plain)
	}
}

// drawPicture draws a picture in the cells of at, with a frame around the one
// chosen, which plays.
func (p *pickerView) drawPicture(screen tcell.Screen, item model.PickerItem, at image.Rectangle, chosen bool) {
	if chosen {
		frameAround(screen, at, accent.Bold(true))
	}
	one := p.a.setPicture(item, at.Size(), chosen && p.a.picker.keys)
	if one == nil || one.rows == nil {
		words := terminal.CleanLine(item.Emoji)
		if words == "" {
			words = "…"
		}
		width := min(terminal.Width(words), at.Dx())
		put(screen, at.Min.X+(at.Dx()-width)/2, at.Min.Y+at.Dy()/2, width, styled(words, dim), plain)
		return
	}
	from := at.Min.Add(at.Size().Sub(one.size).Div(2))
	for y, row := range one.rows {
		put(screen, from.X, from.Y+y, one.size.X, row, plain)
	}
}

// drawRibbon draws the covers of the groups, about the one the list is at.
func (p *pickerView) drawRibbon(screen tcell.Screen, area image.Rectangle) {
	s, list := &p.a.picker, &p.list
	pitch := pickerCover.X + 1
	n := max(area.Dx()/pitch, 1)
	lit := 0
	for i, y := range list.titles {
		if y <= s.top {
			lit = i
		}
	}
	if t, ok := p.chosen(); ok && list.titles[t.group] >= s.top {
		// The last ones never reach the top.
		lit = t.group
	}
	first := max(min(lit-n/2, len(list.groups)-n), 0)
	for x := area.Min.X; x < area.Max.X; x++ {
		screen.SetContent(x, area.Min.Y, tcell.RuneHLine, nil, dim)
	}
	for i := first; i < min(first+n, len(list.groups)); i++ {
		g, x := list.groups[i], area.Min.X+(i-first)*pitch
		at := image.Rect(x, area.Min.Y+1, x+pickerCover.X, area.Max.Y)
		p.ribbon, p.ribbonAt = append(p.ribbon, at), append(p.ribbonAt, i)
		if i == lit {
			for column := range pickerCover.X {
				screen.SetContent(x+column, area.Min.Y, '━', nil, accent.Bold(true))
			}
		}
		if g.sign == "" && list.pixels {
			p.drawPicture(screen, g.items[0], at, false)
			continue
		}
		sign := g.sign
		if sign == "" {
			sign = terminal.CleanLine(g.items[0].Emoji)
		}
		put(screen, x+1, at.Min.Y+(at.Dy()-1)/2, 2, styled(sign, plain), plain)
	}
	if more := len(list.groups) - n; more > 0 && area.Dx() > 12 {
		text := fmt.Sprintf(" %d/%d ", lit+1, len(list.groups))
		put(screen, area.Max.X-terminal.Width(text), area.Min.Y, terminal.Width(text), styled(text, dim), plain)
	}
}

// clipped is a screen that takes what is drawn in an area alone.
type clipped struct {
	tcell.Screen
	area image.Rectangle
}

func (c *clipped) SetContent(x, y int, r rune, more []rune, style tcell.Style) {
	if image.Pt(x, y).In(c.area) {
		c.Screen.SetContent(x, y, r, more, style)
	}
}
