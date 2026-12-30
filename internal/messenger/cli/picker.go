// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/rivo/tview"

	"komarugram/internal/messenger/emojis"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/terminal"
)

// The picker of the message field is that of the windows: emoji, stickers and
// GIFs in three tabs, a search over them, and a ribbon of the sets under them.
// It opens by F2 while there is a field, and takes a column of its own at the
// right where the terminal is wide, or lies over the chat. The keys go to it
// until it closes, or the chat beside it is clicked.

const (
	// pickerTime is how long a page of it may take, and pickerPause how long
	// after a letter what is written is looked for.
	pickerTime  = 90 * time.Second
	pickerPause = 300 * time.Millisecond
	// pickerRecent is how many of those chosen here are kept before what the
	// store tells.
	pickerRecent = 40
)

// picker is its state, of Run's goroutine. It is kept while it is closed.
type picker struct {
	open bool
	// keys is set while the keys go to it, and docked while it has a column.
	keys, docked bool
	tab          model.PickerTab
	// field is the search, and query what is looked for by it.
	field *tview.InputField
	query string

	// page is what the store gave for the tab and the query, loaded once it
	// did; found are the ordinary emoji of the query.
	page            model.PickerPage
	found           []model.PickerItem
	loading, loaded bool
	err             error
	recent          [3][]model.PickerItem
	// hidesPaid is set while what is paid for is left out.
	hidesPaid bool
	// filling are the sets not added that are asked for in full.
	filling map[int64]bool
	// asked numbers what is asked for, for one that comes late to be told, and
	// stop ends what is.
	asked int
	stop  context.CancelFunc

	// version changes with what there is to show.
	version int
	// at is the tile chosen, and id what it is; top is the first row shown.
	at, top int
	id      string
}

func newPicker() picker { return picker{filling: map[int64]bool{}} }

// composerShown reports whether there is a field to write in on the screen.
func (a *App) composerShown() bool {
	return a.session != nil && !a.locked && !a.help && a.screen == screenChats && a.chat != nil &&
		(!a.arranged.narrow || a.inChat) && a.refusal(a.catalog()) == ""
}

// togglePicker opens the picker, gives it the keys back, or closes it.
func (a *App) togglePicker() {
	p := &a.picker
	switch {
	case p.open && p.keys:
		a.closePicker()
	case p.open:
		a.panel, p.keys = nil, true
	case a.composerShown() && a.dialog == nil:
		if _, ok := storeAs[model.ComposerStore](a); !ok {
			return
		}
		a.panel, a.shown, a.set = nil, nil, nil
		a.inChat = true
		p.open, p.keys = true, true
		p.docked = a.docksPicker(a.arranged.w)
		p.hidesPaid = a.hidesPaid()
		p.field.SetText("")
		p.search("")
		a.fillPicker(false)
	default:
		a.tell(a.catalog().T("cli.picker_none"))
	}
}

func (a *App) closePicker() {
	p := &a.picker
	p.open, p.keys = false, false
	p.cancel()
}

// cancel stops what is asked for.
func (p *picker) cancel() {
	p.asked++
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
	p.loading = false
}

// allows reports whether what a tab has may be sent to the chat.
func (a *App) allows(tab model.PickerTab) bool {
	return model.SendPermissionsOf(a.session.Store, a.chat.chat.ID).Allows(model.PickerSendKind(tab))
}

// hidesPaid reports whether the settings leave out what is paid for, where it
// could not be sent.
func (a *App) hidesPaid() bool {
	calm := a.Preferences.VisibilityOf(a.accountID()).Calm
	filter, ok := storeAs[model.LocalEmojiFilter](a)
	return ok && calm.On && calm.HidePaid && filter.CannotSendPaid(a.chat.chat.ID, a.picker.tab == model.PickerEmoji)
}

// turnPicker shows another tab, from its start.
func (a *App) turnPicker(tab model.PickerTab) {
	p := &a.picker
	if tab == p.tab {
		return
	}
	p.cancel()
	p.tab, p.page, p.loaded = tab, model.PickerPage{}, false
	p.hidesPaid = a.hidesPaid()
	p.field.SetText("")
	p.search("")
	p.first()
	a.fillPicker(false)
}

// first goes back to the first tile.
func (p *picker) first() {
	p.version++
	p.at, p.top, p.id = 0, 0, ""
}

// search has another query, of which what was found for the one before stays
// until the next is.
func (p *picker) search(query string) {
	p.query, p.found = query, nil
	p.page.Next = ""
	p.first()
}

// searchPicker looks for what is written, once it is.
func (a *App) searchPicker(text string) {
	p := &a.picker
	query := strings.TrimSpace(text)
	if query == p.query {
		return
	}
	p.cancel()
	p.search(query)
	p.loading = true
	asked := p.asked
	time.AfterFunc(pickerPause, func() {
		a.later(func() {
			if p.asked == asked && p.open {
				a.fillPicker(false)
			}
		})
	})
}

// fillPicker asks for the page of the tab, or with more for the next one of what
// was found.
func (a *App) fillPicker(more bool) {
	p := &a.picker
	store, ok := storeAs[model.ComposerStore](a)
	if !ok {
		return
	}
	p.cancel()
	p.loading, p.err = true, nil
	ctx, cancel := context.WithTimeout(a.ctx, pickerTime)
	p.stop = cancel
	asked := p.asked
	req := model.PickerRequest{Tab: p.tab, Query: p.query, Language: string(a.catalog().Language()), ChatID: a.chat.chat.ID}
	if more {
		req.Offset = p.page.Next
	}
	take := func(page model.PickerPage, err error, renewed bool) {
		if p.asked == asked {
			p.take(page, err, more, renewed)
		}
	}
	a.do("fill the picker", func(err error) { take(model.PickerPage{}, err, false) }, func() func() {
		defer cancel()
		page, err := store.Picker(ctx, req)
		refresher, ok := store.(model.PickerRefresher)
		if err != nil || !page.Stale || !ok {
			return func() { take(page, err, false) }
		}
		// The page kept shows until the one of today comes.
		shown := make(chan struct{})
		a.later(func() { take(page, nil, false); close(shown) })
		renewed, err := refresher.RefreshPicker(ctx, req)
		if err != nil {
			return nil
		}
		select {
		case <-shown:
		case <-ctx.Done():
			return nil
		}
		return func() { take(renewed, nil, true) }
	})
}

// take shows a page that came.
func (p *picker) take(page model.PickerPage, err error, more, renewed bool) {
	p.loading, p.loaded, p.err = false, true, err
	p.version++
	if err != nil {
		return
	}
	if p.hidesPaid {
		page = page.WithoutPaid()
	}
	if more {
		p.page.Items = model.PreferSaved(p.page.Items, page.Items)
		p.page.Next = page.Next
		return
	}
	if renewed {
		// The sets shown in full stay so.
		for i, pack := range page.Featured {
			for _, was := range p.page.Featured {
				if was.ID == pack.ID && was.Complete {
					page.Featured[i] = was
				}
			}
		}
	}
	p.page = page
}

// fillSet asks for the rest of a set not added, of which the page has the first
// ones.
func (a *App) fillSet(id int64) {
	p := &a.picker
	store, ok := storeAs[model.StickerSetStore](a)
	i := p.featured(id)
	if !ok || i < 0 || p.page.Featured[i].Complete || p.filling[id] {
		return
	}
	p.filling[id] = true
	ref, tab := p.page.Featured[i].Ref, p.tab
	var set model.StickerSet
	a.request("load a set not added", func(ctx context.Context) (err error) {
		set, err = store.StickerSet(ctx, ref)
		return err
	}, func(err error) {
		delete(p.filling, id)
		if i := p.featured(id); err == nil && i >= 0 && p.tab == tab {
			pack := &p.page.Featured[i]
			if pack.Items, pack.Complete = set.Items, true; p.hidesPaid {
				pack.Items = model.WithoutPaid(pack.Items)
			}
			p.version++
		}
	})
}

// featured is the place of a set not added, below 0 for none.
func (p *picker) featured(id int64) int {
	for i := range p.page.Featured {
		if p.page.Featured[i].ID == id {
			return i
		}
	}
	return -1
}

// pickerGroup is a part of the list under a title: a set, or a section of the
// emoji.
type pickerGroup struct {
	title string
	items []model.PickerItem
	// sign is what the ribbon has for it, "" for its first item.
	sign string
	// ref opens a set not added, and id is of it.
	ref *model.StickerSetRef
	id  int64
	// large is set for one of pictures, which take more room than an emoji in a
	// text does.
	large bool
}

// The signs of the recent ones and of the sections of the emoji in the ribbon.
var (
	recentSign   = "🕘"
	sectionSigns = [emojis.Count]string{"😀", "🐻", "🍔", "⚽", "🚗", "💡", "💛"}
)

// keycap ends the digits in a square.
const keycap = "\u20e3"

// drawnEmoji are the ordinary emoji of items a terminal draws in two cells: not
// those newer than what is known here of their width, whose rows would move; and
// unless joins is set not those that are several emoji joined, which an old one
// draws one after another over what is beside, nor flags, which are cut letters
// there.
func drawnEmoji(items []model.PickerItem, joins bool) []model.PickerItem {
	joined := func(r rune) bool { return r == '\u200d' || r >= '🇦' && r <= '🇿' }
	var out []model.PickerItem
	for _, item := range items {
		if strings.HasSuffix(item.Emoji, keycap) || terminal.Width(item.Emoji) == emojiCells.X && (joins || !strings.ContainsFunc(item.Emoji, joined)) {
			out = append(out, item)
		}
	}
	return out
}

// groups are the parts of the list, in the order the windows have them.
// joins is whether the terminal draws the emoji that are several joined.
func (p *picker) groups(l localization.Catalog, joins bool) (out []pickerGroup) {
	add := func(g pickerGroup) {
		if len(g.items) > 0 {
			out = append(out, g)
		}
	}
	large := p.tab != model.PickerEmoji
	if p.query != "" {
		items := p.page.Items
		if p.tab == model.PickerEmoji {
			if p.found == nil {
				p.found = append([]model.PickerItem{}, drawnEmoji(emojis.Search(p.query, string(l.Language())), joins)...)
			}
			// The ordinary ones are there at once.
			add(pickerGroup{title: l.T("composer.results"), items: p.found})
			add(pickerGroup{items: items, large: true})
			return out
		}
		add(pickerGroup{title: l.T("composer.results"), items: items, large: large})
		return out
	}
	if p.tab == model.PickerGIF {
		add(pickerGroup{items: p.page.Items, large: true})
		return out
	}
	recent := model.PreferSaved(p.recent[p.tab], p.page.Recent)
	if p.hidesPaid {
		recent = model.WithoutPaid(recent)
	}
	if p.loaded {
		// They are over the rest, which would move as they come.
		add(pickerGroup{title: l.T("composer.recent"), items: recent, sign: recentSign, large: large})
		if p.tab == model.PickerEmoji {
			for i, items := range emojis.Sections() {
				add(pickerGroup{title: l.T(emojis.Titles[i]), items: drawnEmoji(items, joins), sign: sectionSigns[i]})
			}
		}
	}
	for _, pack := range p.page.Packs {
		add(pickerGroup{title: pack.Title, items: pack.Items, large: true, id: pack.ID})
	}
	for _, pack := range p.page.Featured {
		add(pickerGroup{title: l.T("composer.featured") + ": " + pack.Title, items: pack.Items, large: true, id: pack.ID, ref: &pack.Ref})
	}
	return out
}

// choosePicked puts the emoji chosen in the field, or sends the sticker or the
// GIF, asking first where the settings say so.
func (a *App) choosePicked(item model.PickerItem) {
	p, l := &a.picker, a.catalog()
	if !a.composerShown() {
		return
	}
	if !a.allows(p.tab) {
		a.tell(l.SendRestriction(model.SendPermissionsOf(a.session.Store, a.chat.chat.ID), model.PickerSendKind(p.tab)))
		return
	}
	tab := p.tab
	if tab == model.PickerEmoji {
		text := item.Emoji
		if text == "" {
			return
		}
		if item.Custom {
			text = a.composedMark(item)
		}
		field := a.composer()
		_, from, to := field.GetSelection()
		field.Replace(from, to, text)
		a.rememberPicked(tab, item)
		return
	}
	send := func() {
		msg := model.OutgoingMessage{RandomID: model.RandomID(), Item: &item}
		if err := errors.Join(msg.Validate(), model.SendPermissionsOf(a.session.Store, a.chat.chat.ID).Check(model.ItemSendKind(item))); err != nil {
			a.tell(l.T("composer.send_failed") + ": " + terminal.CleanLine(err.Error()))
			return
		}
		a.deliver(msg, nil)
		a.rememberPicked(tab, item)
	}
	a.closePicker()
	prefs := a.Preferences.Global()
	question := ""
	switch {
	case tab == model.PickerStickers && prefs.ConfirmSticker:
		question = "confirm.sticker"
	case tab == model.PickerGIF && prefs.ConfirmGIF:
		question = "confirm.gif"
	default:
		send()
		return
	}
	a.ask(&dialog{title: l.T(question), text: []line{styled(terminal.CleanLine(item.Emoji), plain)},
		rows: []choice{{text: l.T("confirm.send"), act: send}, {text: l.T("history.cancel")}}})
}

// rememberPicked has item first among the recent ones.
func (a *App) rememberPicked(tab model.PickerTab, item model.PickerItem) {
	if tab == model.PickerGIF {
		// Its list is of those saved.
		return
	}
	p := &a.picker
	recent := model.PreferSaved([]model.PickerItem{item}, p.recent[tab])
	p.recent[tab] = recent[:min(len(recent), pickerRecent)]
	p.version++
	if store, ok := storeAs[model.PickerRecentStore](a); ok {
		a.request("remember what was picked", func(ctx context.Context) error { return store.RememberPicker(ctx, tab, item) }, func(error) {})
	}
}
