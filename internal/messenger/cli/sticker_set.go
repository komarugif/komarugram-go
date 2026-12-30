// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"fmt"
	"image"
	"slices"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/terminal"
)

// A set of stickers opens over the chat, as a grid. One of a set may take a
// hundred frames, and the whole of it all the line to the terminal has: only the
// sticker chosen plays, and nothing else on the screen. One left stands still
// at the frame it was at, and goes on from it when it is chosen again.

const (
	// setColumns and setRows are the most stickers in a row and rows of them,
	// about as many as the windows show.
	setColumns, setRows = 5, 5
)

// setBox is the most cells a sticker of a set takes in pixels, and setEmojiBox
// a custom emoji. Of characters nothing could be told in it: there each has the
// room of one among the messages.
var setBox, setEmojiBox = image.Pt(12, 6), image.Pt(8, 4)

// shownSet is the set open over the chat.
type shownSet struct {
	ref model.StickerSetRef
	// from is the media of the sticker it was opened by, chosen at first.
	from string
	// pack is nil until the set is there, and err why it is not. fresh is set
	// once it is as Telegram has it, and not as it was kept.
	pack  *model.StickerSet
	err   error
	fresh bool
	// at is the sticker chosen, and top the first row shown.
	at, top int
}

// chosen is the id of the sticker chosen, "" while there is none.
func (s *shownSet) chosen() string {
	if s == nil || s.pack == nil || s.at >= len(s.pack.Items) {
		return ""
	}
	return s.pack.Items[s.at].ID
}

// take shows pack, with the same sticker chosen as before.
func (s *shownSet) take(pack model.StickerSet) {
	id := s.chosen()
	at := slices.IndexFunc(pack.Items, func(i model.PickerItem) bool {
		if id != "" {
			return i.ID == id
		}
		return i.Media.Media != nil && i.Media.Media.ID == s.from
	})
	if at < 0 {
		at = min(s.at, max(len(pack.Items)-1, 0))
	}
	s.pack, s.err, s.at = &pack, nil, at
}

// setOf is the set m is a sticker of, nil for none that can be shown.
func (a *App) setOf(m model.Message) *model.StickerSetRef {
	if _, ok := storeAs[model.StickerSetStore](a); !ok || m.Kind != model.MessageSticker || m.Media == nil {
		return nil
	}
	return m.Media.StickerSet
}

// opens reports whether there is something of m to open.
func (a *App) opens(m model.Message) bool { return a.Viewable(m) || a.setOf(m) != nil }

// openSet shows a set over the chat, at the sticker of a media.
func (a *App) openSet(ref model.StickerSetRef, from string) {
	a.set = &shownSet{ref: ref, from: from}
	a.loadSet(a.set)
}

// loadSet asks for s: as it was kept, at once, and then of Telegram.
func (a *App) loadSet(s *shownSet) {
	store, ok := storeAs[model.StickerSetStore](a)
	if !ok {
		return
	}
	s.err = nil
	kept, _ := storeAs[model.StickerSetCache](a)
	var pack model.StickerSet
	a.request("load a sticker set", func(ctx context.Context) (err error) {
		if kept != nil {
			if old, ok := kept.CachedStickerSet(ctx, s.ref); ok {
				a.later(func() {
					if !s.fresh {
						s.take(old)
					}
				})
			}
		}
		pack, err = store.StickerSet(ctx, s.ref)
		return err
	}, func(err error) {
		if err != nil {
			// One that was kept stays, without Telegram.
			s.err = err
			return
		}
		s.fresh = true
		s.take(pack)
	})
}

// setPicture is what shows of a sticker of a set in a box of cells, nil for
// nothing: it plays while it is chosen, and else stands still at the frame it
// was left at.
func (a *App) setPicture(item model.PickerItem, box image.Point, chosen bool) *picture {
	p, m := &a.pictures, item.Media
	of, key, ok := p.keyOf(m, box)
	bare := !ok && a.plays(m)
	if bare {
		// A GIF Telegram gives no still of tells its size itself.
		media := *m.Media
		media.Thumbnail = m.Media
		whole := m
		whole.Media = &media
		of, key, ok = p.keyOf(whole, box)
	}
	switch {
	case !ok:
		return nil
	case p.still:
		return a.settling(m, box)
	case !a.plays(m):
		return a.draw(m, of, key, false)
	}
	// Each is at a frame of its own, whatever its media.
	key.media = "set/" + item.ID
	moving := key
	moving.media += "/moving"
	at := a.stopped[item.ID]
	if chosen || p.kept[moving] != nil {
		one := a.reel(m, moving, false, at)
		if one.reel.item = item.ID; one.rows != nil {
			return one
		}
	}
	if bare {
		return nil
	}
	if m.Kind != model.MessageSticker {
		// It has one still, at whatever frame it was left.
		at = 0
	}
	first := p.kept[key]
	key.step = at
	one := a.draw(m, of, key, false)
	if one.rows == nil && first != nil && first.rows != nil {
		return first
	}
	return one
}

// holdReels has the GIFs and the stickers stand still that are not to play:
// all but the sticker chosen in the set open, or in the picker, and without one
// those of these.
func (a *App) holdReels() {
	playing := a.set.chosen()
	if playing == "" {
		playing = a.pickerView.playing()
	}
	for _, one := range a.pictures.kept {
		r := one.reel
		if r == nil || r.graphic == nil || r.held == (r.item != playing) {
			continue
		}
		r.held = !r.held
		at := a.pictures.canvas.HoldReel(r.graphic, r.held)
		if r.held && r.item != "" && one.rows != nil && r.room > 0 {
			// The terminal may forget it before it is chosen again.
			a.stopped[r.item] = at
		}
	}
}

// setView draws the set open over the chat, and takes its keys.
type setView struct {
	*tview.Box
	a     *App
	frame *tview.Box
	// columns and rows are how many stickers the frame drawn has room for, and
	// areas where those it shows are, the first of them the one numbered from.
	columns, rows, from int
	areas               []image.Rectangle
}

func newSetView(a *App) *setView {
	return &setView{Box: tview.NewBox(), a: a, frame: tview.NewBox().SetBorder(true), columns: 1, rows: 1}
}

// step chooses the sticker so many on, staying in the set.
func (p *setView) step(n int) {
	s := p.a.set
	if s.pack == nil || len(s.pack.Items) == 0 {
		return
	}
	last := len(s.pack.Items) - 1
	to := s.at + n
	switch column := s.at % p.columns; {
	case n%p.columns != 0:
	case to < 0:
		to = column
	case to > last:
		// The last row may end before the column.
		if to = last - last%p.columns + column; to > last {
			to = last
		}
	}
	s.at = min(max(to, 0), last)
}

func (p *setView) InputHandler() func(*tcell.EventKey, func(tview.Primitive)) {
	return p.WrapInputHandler(func(k *tcell.EventKey, _ func(tview.Primitive)) {
		a := p.a
		if a.set == nil {
			return
		}
		switch k.Key() {
		case tcell.KeyEscape:
			a.set = nil
		case tcell.KeyLeft:
			p.step(-1)
		case tcell.KeyRight:
			p.step(1)
		case tcell.KeyUp:
			p.step(-p.columns)
		case tcell.KeyDown:
			p.step(p.columns)
		case tcell.KeyPgUp:
			p.step(-p.columns * p.rows)
		case tcell.KeyPgDn:
			p.step(p.columns * p.rows)
		case tcell.KeyHome:
			a.set.at = 0
		case tcell.KeyEnd:
			if a.set.pack != nil {
				a.set.at = max(len(a.set.pack.Items)-1, 0)
			}
		case tcell.KeyRune:
			if latin(k.Rune()) == 'q' {
				a.set = nil
			}
		}
	})
}

// mouse takes a click on a sticker, which chooses it, or beside the set, which
// closes it; and the wheel, which goes from row to row.
func (p *setView) mouse(x, y int, click bool, wheel int) {
	switch {
	case wheel != 0:
		p.step(wheel * p.columns)
	case click && !p.frame.InRect(x, y):
		p.a.set = nil
	case click && p.a.set.pack != nil:
		if i := slices.IndexFunc(p.areas, func(at image.Rectangle) bool { return image.Pt(x, y).In(at) }); i >= 0 {
			p.a.set.at = min(p.from+i, max(len(p.a.set.pack.Items)-1, 0))
		}
	}
}

func (p *setView) Draw(screen tcell.Screen) {
	a, s := p.a, p.a.set
	_, _, w, h := p.GetRect()
	p.areas = p.areas[:0]
	if s == nil || a.session == nil || w < 8 || h < 6 {
		return
	}
	l := a.catalog()
	title, note := l.T("stickers.title"), l.T("history.loading")
	switch {
	case s.pack != nil:
		count := "stickers.count"
		if s.pack.Emoji {
			count = "stickers.emoji_count"
		}
		title = terminal.CleanLine(s.pack.Title) + " · " + l.Count(count, len(s.pack.Items), nil)
	case s.err != nil:
		note = l.T("stickers.failed") + ": " + terminal.CleanLine(settingrules.ErrorText(s.err)) + " · Ctrl+R"
	}
	title = " " + terminal.Cut(title, w-6) + " "
	if s.pack == nil || len(s.pack.Items) == 0 {
		if s.pack != nil {
			note = ""
		}
		inner := min(max(terminal.Width(title), terminal.Width(note))+2, w-2)
		left, top := p.open(screen, title, image.Pt(inner, 1))
		put(screen, left, top, inner, styled(" "+note, dim), plain)
		return
	}

	// Each has its box, with a cell between them for the frame of the one
	// chosen; the last row tells of it.
	items, box := s.pack.Items, setBox
	switch {
	case a.pictures.canvas == nil:
		box = stickerBox
	case s.pack.Emoji:
		box = setEmojiBox
	}
	box = image.Pt(min(box.X, w-4), min(box.Y, h-5))
	pitch := box.Add(image.Pt(1, 1))
	p.columns = min(max((w-3)/pitch.X, 1), setColumns, len(items))
	all := (len(items) + p.columns - 1) / p.columns
	p.rows = min(max((h-4)/pitch.Y, 1), setRows, all)
	row := s.at / p.columns
	s.top = max(min(s.top, row, all-p.rows), row-p.rows+1)
	grid := image.Pt(p.columns*pitch.X+1, p.rows*pitch.Y+1)
	inner := image.Pt(min(max(grid.X, terminal.Width(title)+2), w-2), grid.Y+1)
	left, top := p.open(screen, title, inner)
	corner := image.Pt(left+(inner.X-grid.X)/2, top)
	p.from = s.top * p.columns
	for i, item := range items[p.from:min(p.from+p.columns*p.rows, len(items))] {
		at := image.Rectangle{Max: box}.Add(corner.Add(image.Pt(i%p.columns*pitch.X+1, i/p.columns*pitch.Y+1)))
		p.areas = append(p.areas, at)
		chosen := p.from+i == s.at
		if chosen {
			frameAround(screen, at, accent.Bold(true))
		}
		one := a.setPicture(item, box, chosen)
		if one == nil || one.rows == nil {
			// What it is for, until it is there.
			words := terminal.CleanLine(item.Emoji)
			put(screen, at.Min.X+max(box.X-terminal.Width(words), 0)/2, at.Min.Y+box.Y/2, min(terminal.Width(words), box.X), styled(words, plain), plain)
			continue
		}
		from := at.Min.Add(box.Sub(one.size).Div(2))
		for y, row := range one.rows {
			put(screen, from.X, from.Y+y, one.size.X, row, plain)
		}
	}
	told := styled(fmt.Sprintf(" %d/%d ", s.at+1, len(items)), dim)
	told = append(told, span{terminal.CleanLine(items[s.at].Emoji), plain})
	put(screen, left, top+grid.Y, inner.X, told, plain)
}

// open draws the frame of the set, with a room of inner in it, and returns the
// first cell of that.
func (p *setView) open(screen tcell.Screen, title string, inner image.Point) (left, top int) {
	x, y, w, h := p.GetRect()
	left, top = x+(w-inner.X-2)/2, y+(h-inner.Y-2)/2
	p.frame.SetRect(left, top, inner.X+2, inner.Y+2)
	p.frame.SetTitle(tview.Escape(title))
	p.frame.Draw(screen)
	return left + 1, top + 1
}

// frameAround draws a frame in the cells around at.
func frameAround(screen tcell.Screen, at image.Rectangle, style tcell.Style) {
	at = at.Inset(-1)
	right, bottom := at.Max.X-1, at.Max.Y-1
	for x := at.Min.X + 1; x < right; x++ {
		screen.SetContent(x, at.Min.Y, tcell.RuneHLine, nil, style)
		screen.SetContent(x, bottom, tcell.RuneHLine, nil, style)
	}
	for y := at.Min.Y + 1; y < bottom; y++ {
		screen.SetContent(at.Min.X, y, tcell.RuneVLine, nil, style)
		screen.SetContent(right, y, tcell.RuneVLine, nil, style)
	}
	screen.SetContent(at.Min.X, at.Min.Y, tcell.RuneULCorner, nil, style)
	screen.SetContent(right, at.Min.Y, tcell.RuneURCorner, nil, style)
	screen.SetContent(at.Min.X, bottom, tcell.RuneLLCorner, nil, style)
	screen.SetContent(right, bottom, tcell.RuneLRCorner, nil, style)
}
