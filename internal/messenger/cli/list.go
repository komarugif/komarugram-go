// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/terminal"
)

// chatList is the list of chats: of a folder, or of those a search leaves.
type chatList struct {
	// tab is the folder shown, by its place in tabs.
	tab int
	// selected is the chat chosen, with the message of it found, and index
	// its place, for when it goes; top is the first on the screen.
	selected   int64
	message    model.MessageID
	index, top int
	// width and rows are the cells of the screen the list has.
	width, rows int
	searching   bool
	global      globalSearch
	// scrolled is set while the wheel has the list elsewhere than at the
	// chosen chat.
	scrolled bool
	// chats and tabs are those of the last frame, or of the key taken.
	chats []entry
	tabs  []tab
}

// tab is a folder, or the archive.
type tab struct {
	title   string
	folder  model.Folder
	archive bool
}

func (a *App) folders(l localization.Catalog, dialogs []model.Chat) []tab {
	var out []tab
	for _, folder := range a.session.Store.Folders() {
		title := a.oneLine(folder.Title, folder.TitleEntities)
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

// refreshList takes the chats of the list, and the folders, from the store.
func (a *App) refreshList(l localization.Catalog) {
	var chats []model.Chat
	dialogs := model.DialogsOf(a.session.Store)
	tabs := a.folders(l, dialogs)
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
		if t.folder.ID == 0 {
			// They have no folder.
			chats = model.ByLastTime(chats, a.secretRows(l))
		}
	}
	if query := strings.ToLower(strings.TrimSpace(a.search.GetText())); query != "" {
		var found []model.Chat
		for _, c := range chats {
			if strings.Contains(strings.ToLower(l.ChatTitle(c)), query) {
				found = append(found, c)
			}
		}
		chats = found
	}
	s := &a.list
	s.chats, s.tabs = entriesOf(chats), tabs
	label := " / "
	if s.global.on {
		s.chats, label = a.foundEverywhere(l), " // "
	}
	a.search.SetLabel(label)
	s.place(s.chats)
	// The chosen chat is shown whole: the table knows of rows alone.
	rows := max(s.rows/listRow, 1)
	if !s.scrolled {
		s.top = max(min(s.top, s.index), s.index-rows+1)
	}
	s.top = max(min(s.top, len(s.chats)-rows), 0)
	// While the keys go to the chat its row is only marked. The table brings
	// the row it has chosen into sight: scrolled away from it, it has none.
	inSight := s.index >= s.top && s.index < s.top+rows
	a.table.SetSelectable(!a.inChat && inSight, false).Select(s.index*listRow, 0).SetOffset(s.top*listRow, 0)
}

// place finds the chosen chat among chats, or the one that took its place.
func (s *chatList) place(chats []entry) {
	if i := slices.IndexFunc(chats, func(c entry) bool { return c.ID == s.selected && c.message == s.message }); i >= 0 {
		s.index = i
	}
	s.index = max(min(s.index, len(chats)-1), 0)
	if len(chats) > 0 {
		s.selected, s.message = chats[s.index].ID, chats[s.index].message
	}
}

// buildList makes the widgets of the list.
func (a *App) buildList() {
	a.table = tview.NewTable().SetContent(listContent{a: a}).SetSelectable(true, false).SetSelectedStyle(inverse)
	a.table.SetInputCapture(a.listKey)
	a.search = tview.NewInputField().SetLabel(" / ").SetLabelStyle(bold).SetFieldStyle(bold)
	a.search.SetInputCapture(a.searchKey)
	a.search.SetChangedFunc(func(string) { a.list.index, a.list.selected, a.list.message, a.list.scrolled = 0, 0, 0, false })
	a.tabs = newBar(plain, func(int) []line {
		// The one shown is the first: there may be more than fit.
		var out line
		for i := range a.list.tabs {
			style := dim
			if i == 0 {
				style = accent.Bold(true)
			}
			out = append(out, a.emojiLine(" "+a.list.tabs[(a.list.tab+i)%len(a.list.tabs)].title+" ", style)...)
		}
		return []line{out}
	})
	a.listed = tview.NewFlex().SetDirection(tview.FlexRow)
}

// moveList chooses the chat by places from the chosen one.
func (a *App) moveList(by int) {
	if s := &a.list; len(s.chats) > 0 {
		s.index = max(min(s.index+by, len(s.chats)-1), 0)
		s.selected, s.message = s.chats[s.index].ID, s.chats[s.index].message
	}
}

// turnTo shows folder tab.
func (a *App) turnTo(tab int) {
	a.endSearch()
	a.list = chatList{tab: tab, width: a.list.width, rows: a.list.rows}
}

// endSearch shows the folder again.
func (a *App) endSearch() {
	a.endGlobal()
	a.list.searching = false
	a.search.SetText("")
}

// listKey takes a key of the list, and returns nil: the choice is of a chat,
// which moves as messages come, not of the table's row.
func (a *App) listKey(k *tcell.EventKey) *tcell.EventKey {
	s := &a.list
	if a.session == nil {
		if k.Key() == tcell.KeyRune {
			switch latin(k.Rune()) {
			case 'q':
				a.stop()
			case 'a':
				a.screen = screenAccounts
			}
		}
		return nil
	}
	a.refreshList(a.catalog())
	s.scrolled = false
	turn := func(by int) { a.turnTo((s.tab + by + len(s.tabs)) % len(s.tabs)) }
	page := max(s.rows/listRow-1, 1)
	switch k.Key() {
	case tcell.KeyUp:
		a.moveList(-1)
	case tcell.KeyDown:
		a.moveList(1)
	case tcell.KeyPgUp:
		a.moveList(-page)
	case tcell.KeyPgDn:
		a.moveList(page)
	case tcell.KeyHome:
		a.moveList(-len(s.chats))
	case tcell.KeyEnd:
		a.moveList(len(s.chats))
	case tcell.KeyTab:
		turn(1)
	case tcell.KeyBacktab:
		turn(-1)
	case tcell.KeyEnter, tcell.KeyRight:
		s.searching = false
		if len(s.chats) > 0 {
			a.openEntry(s.chats[s.index])
		}
	case tcell.KeyEscape:
		a.endSearch()
	case tcell.KeyRune:
		if k.Modifiers()&(tcell.ModAlt|tcell.ModCtrl) != 0 {
			return nil
		}
		switch latin(k.Rune()) {
		case '/', '.':
			// "." is the key of "/" in the Russian layout.
			a.endSearch()
			s.searching = true
		case 'j':
			a.moveList(1)
		case 'k':
			a.moveList(-1)
		case 's':
			a.screen = screenSettings
		case 'a':
			a.screen = screenAccounts
		case '?', ',':
			a.help = true
		case 'q':
			a.stop()
		}
	}
	return nil
}

// searchKey has the keys that move and open work while a search is written.
func (a *App) searchKey(k *tcell.EventKey) *tcell.EventKey {
	switch k.Key() {
	case tcell.KeyUp, tcell.KeyDown, tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyEnter, tcell.KeyEscape, tcell.KeyTab, tcell.KeyBacktab:
		return a.listKey(k)
	case tcell.KeyRune:
		if r := k.Rune(); (r == '/' || r == '.') && a.search.GetText() == "" && !a.list.global.on && a.startGlobal() {
			return nil
		}
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if a.search.GetText() == "" {
			a.endGlobal()
		}
	}
	return k
}

func newChatView(c model.Chat) *chatView {
	return &chatView{chat: c, revealed: map[model.MessageID]bool{}, waves: map[model.MessageID]*wave{}, rows: map[int][]line{}, media: map[int][]mediaArea{}, areas: map[int][]stopArea{}}
}

// openChat shows c, with the keys going to it.
func (a *App) openChat(c model.Chat) {
	if c.Kind == model.KindCommunity {
		a.tell(a.catalog().T("cli.community"))
		return
	}
	a.inChat = true
	if a.chat != nil && a.chat.queue != nil {
		a.closeQueue()
	}
	if a.chat != nil && a.chat.chat.ID == c.ID {
		return
	}
	a.closePicker()
	a.leavePrivate()
	a.dialog, a.inChat = nil, true
	if c.Kind == model.KindSecret {
		a.chat = newChatView(c)
		p := a.newPrivate(c)
		a.chat.source, a.chat.private, a.chat.restored, a.chat.following = p, p, true, true
		if p.state.State == secretchat.Invited {
			a.openChatMenu()
		}
		return
	}
	if a.chat != nil {
		// Spoilers uncovered are covered again, as in the client with windows.
		a.chat.concealAll()
	}
	if a.chat = a.views[c.ID]; a.chat == nil {
		a.chat = newChatView(c)
		a.views[c.ID] = a.chat
	}
	if s, ok := a.session.Store.(model.UnreadOpener); ok {
		s.OpenUnread(c.ID)
	}
}

// listRow is how many rows a chat takes.
const listRow = 2

// listContent is the list as the table asks for it, by the cells on the
// screen alone: a chat is two rows, its name and time, and its last message
// and how many are unread. They are one column: a table's columns are as wide
// in every row, and a last message has more to say than a time.
type listContent struct {
	tview.TableContentReadOnly
	a *App
}

func (c listContent) GetRowCount() int {
	if n := len(c.a.list.chats); n > 0 {
		return n * listRow
	}
	return len(c.a.noChats(c.a.catalog()))
}
func (c listContent) GetColumnCount() int { return 1 }

// noChats is what the list says when it is empty.
func (a *App) noChats(l localization.Catalog) []string {
	words := l.T("chat.not_found")
	g := a.list.global
	switch {
	case a.session == nil:
		words = l.T("history.loading")
	case g.on && a.search.GetText() == "":
		words = l.T("search.hint")
	case g.on && (g.results.Loading || g.results.Err != nil):
		words = a.searchStatus(l)
	case !g.on && a.search.GetText() == "" && len(model.DialogsOf(a.session.Store)) == 0:
		words = l.T("history.loading")
	}
	return terminal.Wrap(terminal.CleanLine(words), a.list.width-2)
}

func (c listContent) GetCell(row, _ int) *tview.TableCell {
	a, l := c.a, c.a.catalog()
	if len(a.list.chats) == 0 {
		rows := a.noChats(l)
		if row >= len(rows) {
			return nil
		}
		return tview.NewTableCell(" " + tview.Escape(rows[row])).SetStyle(dim).SetSelectable(false)
	}
	i := row / listRow
	if i >= len(a.list.chats) {
		return nil
	}
	chat, chosen := a.list.chats[i], i == a.list.index
	mark, style := " ", plain
	if chosen {
		mark = "▌"
		if !a.inChat {
			style = inverse
		}
	}
	// cell has left at the one end of the row and right at the other, each
	// under a tag of its own. What others wrote is no tag.
	title := terminal.CleanLine(l.ChatTitle(chat.Chat))
	secret := chat.Kind == model.KindSecret
	cell := func(left, leftTag, right, rightTag string) *tview.TableCell {
		before := styled(mark, plain)
		if a.drawsAvatars() {
			before = append(append(before, a.avatar(faceOf(chat.Chat, title), listAvatar)[row%listRow]...), span{" ", plain})
		}
		room := a.list.width - before.width()
		left = terminal.Cut(left, room-terminal.Width(right)-1)
		pad := repeat(" ", room-terminal.Width(left)-terminal.Width(right))
		tagged := ""
		for _, s := range append(before, a.emojiLine(left, plain)...) {
			switch fg, bg, _ := s.style.Decompose(); {
			case s.style == cover:
				tagged += coverTag + s.text + "[-:-:-]"
			case bg.IsRGB():
				// A cell of an avatar that is not there yet.
				tagged += fmt.Sprintf("[white:#%06x:b]", bg.Hex()) + s.text + "[-:-:-]"
			case fg.IsRGB():
				// A cell of a picture, which its color tells.
				tagged += fmt.Sprintf("[#%06x]", fg.Hex()) + s.text + "[-:-:-]"
			default:
				tagged += leftTag + tview.Escape(s.text) + "[-:-:-]"
			}
		}
		return tview.NewTableCell(tagged + pad + rightTag + tview.Escape(right)).SetStyle(style).SetTransparency(false)
	}
	if row%listRow == 0 {
		when := ""
		date := chat.LastTime
		if chat.message != 0 {
			date = chat.date
		}
		if !date.IsZero() {
			when = l.ChatTime(date.Local(), a.Now()) + " "
		}
		// The table marks the row chosen, a chat's first; the second has
		// the mark of its style.
		if secret {
			return cell("🔒 "+title, "[green::b]", when, "[::d]").SetSelectedStyle(style)
		}
		return cell(title, "[::b]", when, "[::d]").SetSelectedStyle(style)
	}
	if chat.words != "" {
		return cell(chat.words, "[::d]", "", "[::d]").SetSelectable(false)
	}
	unread, badge := "", "[teal::b]"
	if chat.Unread > 0 {
		unread = strconv.Itoa(chat.Unread) + " "
	}
	if chat.Muted {
		badge = "[::d]"
	}
	last := chat.Last
	last.Text = a.oneLine(last.Text, last.Entities)
	sender, words := l.Preview(last, title, chat.Kind == model.KindChannel)
	if sender != "" {
		words = sender + ": " + words
	}
	return cell(terminal.CleanLine(words), "[::d]", unread, badge).SetSelectable(false)
}
