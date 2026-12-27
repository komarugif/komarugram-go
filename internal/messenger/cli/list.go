// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"slices"
	"strconv"
	"strings"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/terminal"
)

// chatList is the list of chats: of a folder, or of those a search leaves.
type chatList struct {
	// tab is the folder shown, by its place in tabs.
	tab int
	// selected is the chat chosen, and index its place, for when it goes.
	selected   int64
	index, top int
	search     editor
	searching  bool
}

// tab is a folder, or the archive.
type tab struct {
	title   string
	folder  model.Folder
	archive bool
}

func (a *App) tabs(l localization.Catalog, dialogs []model.Chat) []tab {
	var out []tab
	for _, folder := range a.session.Store.Folders() {
		title := terminal.CleanLine(folder.Title)
		if folder.ID == 0 {
			title = l.T("nav.all")
		}
		out = append(out, tab{title: title, folder: folder})
	}
	if len(out) == 0 {
		out = []tab{{title: l.T("nav.all")}}
	}
	archived := func(c model.Chat) bool { return c.Archived }
	if a.Preferences.VisibilityOf(a.session.ID).ChatArchive && slices.ContainsFunc(dialogs, archived) {
		out = append(out, tab{title: l.T("nav.archive"), archive: true})
	}
	return out
}

// listed are the chats of the list, with the tab they are of.
func (a *App) listed(l localization.Catalog) (chats []model.Chat, tabs []tab) {
	dialogs := model.DialogsOf(a.session.Store)
	tabs = a.tabs(l, dialogs)
	a.list.tab = min(a.list.tab, len(tabs)-1)
	switch t := tabs[a.list.tab]; {
	case t.archive:
		for _, c := range dialogs {
			if c.Archived {
				chats = append(chats, c)
			}
		}
	default:
		chats = t.folder.Chats(dialogs)
	}
	if query := strings.ToLower(strings.TrimSpace(a.list.search.text)); query != "" {
		var found []model.Chat
		for _, c := range chats {
			if strings.Contains(strings.ToLower(l.ChatTitle(c)), query) {
				found = append(found, c)
			}
		}
		chats = found
	}
	return chats, tabs
}

// place finds the chosen chat among chats, or the one that took its place.
func (s *chatList) place(chats []model.Chat) {
	if i := slices.IndexFunc(chats, func(c model.Chat) bool { return c.ID == s.selected }); i >= 0 {
		s.index = i
	}
	s.index = max(min(s.index, len(chats)-1), 0)
	if len(chats) > 0 {
		s.selected = chats[s.index].ID
	}
}

func (a *App) listKey(k terminal.Key) {
	s := &a.list
	if a.session == nil {
		switch latin(k.Rune) {
		case 'q':
			a.quit = true
		case 'a':
			a.screen = screenAccounts
		}
		return
	}
	chats, tabs := a.listed(a.catalog())
	s.place(chats)
	move := func(by int) {
		if len(chats) > 0 {
			s.index = max(min(s.index+by, len(chats)-1), 0)
			s.selected = chats[s.index].ID
		}
	}
	turn := func(by int) {
		*s = chatList{tab: (s.tab + by + len(tabs)) % len(tabs)}
	}
	switch k.Code {
	case terminal.Up:
		move(-1)
	case terminal.Down:
		move(1)
	case terminal.PageUp:
		move(-10)
	case terminal.PageDown:
		move(10)
	case terminal.Home:
		move(-len(chats))
	case terminal.End:
		move(len(chats))
	case terminal.Tab:
		turn(1)
	case terminal.BackTab:
		turn(-1)
	case terminal.Enter, terminal.Right:
		if s.searching && k.Code == terminal.Right && s.search.edit(k) {
			return
		}
		s.searching = false
		if len(chats) > 0 {
			a.openChat(chats[s.index])
		}
	case terminal.Escape:
		s.search, s.searching = editor{}, false
	default:
		if s.searching {
			s.search.edit(k)
			s.index = 0
			return
		}
		if k.Code != terminal.Char || k.Ctrl || k.Alt {
			return
		}
		switch latin(k.Rune) {
		case '/', '.':
			// "." is the key of "/" in the Russian layout.
			s.search, s.searching = editor{}, true
		case 'j':
			move(1)
		case 'k':
			move(-1)
		case 's':
			a.screen = screenSettings
		case 'a':
			a.screen = screenAccounts
		case '?', ',':
			a.help = true
		case 'q':
			a.quit = true
		}
	}
}

// openChat shows c, with the keys going to it.
func (a *App) openChat(c model.Chat) {
	if c.Kind == model.KindCommunity {
		a.tell(a.catalog().T("cli.community"))
		return
	}
	a.inChat = true
	if a.chat != nil && a.chat.chat.ID == c.ID {
		return
	}
	if a.chat = a.views[c.ID]; a.chat == nil {
		a.chat = &chatView{chat: c, revealed: map[model.MessageID]bool{}}
		a.views[c.ID] = a.chat
	}
	if s, ok := a.session.Store.(model.UnreadOpener); ok {
		s.OpenUnread(c.ID)
	}
}

// listRow is how many rows a chat takes.
const listRow = 2

func (a *App) drawList(f *terminal.Frame, x, top, w, bottom int, l localization.Catalog) {
	s := &a.list
	chats, tabs := a.listed(l)
	s.place(chats)
	// The tabs, the one shown first: there may be more than fit.
	var line terminal.Line
	if s.searching || s.search.text != "" {
		line = terminal.Text(" / "+s.search.text, terminal.Style{Bold: true})
		if s.searching && !a.inChat {
			f.Cursor, f.CursorX, f.CursorY = true, min(x+3+terminal.Width(s.search.text[:s.search.at]), x+w-1), top
		}
	} else {
		for i := range tabs {
			style := terminal.Style{Dim: true}
			if i == 0 {
				style = terminal.Style{Bold: true, Color: terminal.Cyan}
			}
			line = append(line, terminal.Span{Text: " " + tabs[(s.tab+i)%len(tabs)].title + " ", Style: style})
		}
	}
	f.Put(x, top, w, line, terminal.Style{})
	top++
	rows := max((bottom-top)/listRow, 1)
	s.top = max(min(s.top, s.index), s.index-rows+1)
	s.top = max(min(s.top, len(chats)-rows), 0)
	if len(chats) == 0 {
		text := l.T("chat.not_found")
		if s.search.text == "" && len(model.DialogsOf(a.session.Store)) == 0 {
			text = l.T("history.loading")
		}
		f.Put(x+1, top, w-1, terminal.Text(text, terminal.Style{Dim: true}), terminal.Style{})
		return
	}
	for i := s.top; i < len(chats) && i < s.top+rows; i++ {
		a.drawListed(f, x, top+(i-s.top)*listRow, w, bottom, chats[i], i == s.index, l)
	}
}

// drawListed draws chat c of the list on two rows: its name and time, its
// last message and how many are unread.
func (a *App) drawListed(f *terminal.Frame, x, y, w, bottom int, c model.Chat, selected bool, l localization.Catalog) {
	base := terminal.Style{Reverse: selected && !a.inChat}
	mark := " "
	if selected {
		mark = "▌"
	}
	title := terminal.CleanLine(l.ChatTitle(c))
	when := ""
	if !c.LastTime.IsZero() {
		when = " " + l.ChatTime(c.LastTime.Local(), a.Now()) + " "
	}
	ww := terminal.Width(when)
	bold, dim := base, base
	bold.Bold, dim.Dim = true, !base.Reverse
	f.Put(x, y, w-ww, terminal.Line{{Text: mark, Style: base}, {Text: title, Style: bold}}, base)
	f.Put(x+w-ww, y, ww, terminal.Text(when, dim), base)
	if y+1 >= bottom {
		return
	}
	unread := ""
	if c.Unread > 0 {
		unread = " " + strconv.Itoa(c.Unread) + " "
	}
	uw := terminal.Width(unread)
	badge := bold
	if badge.Color = terminal.Cyan; c.Muted {
		badge = dim
	}
	last := c.Last
	last.Text = maskSpoilers(last.Text, last.Entities)
	sender, text := l.Preview(last, title, c.Kind == model.KindChannel)
	if sender != "" {
		text = sender + ": " + text
	}
	f.Put(x, y+1, w-uw, terminal.Line{{Text: mark, Style: base}, {Text: terminal.CleanLine(text), Style: dim}}, base)
	f.Put(x+w-uw, y+1, uw, terminal.Text(unread, badge), base)
}
