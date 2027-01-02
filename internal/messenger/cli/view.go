// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"image"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/terminal"
)

// The least the screen draws in, and from what width the list and the chat
// are side by side.
const (
	minWidth, minHeight = 24, 8
	bothWidth           = 72
)

// widgets are what the client is drawn with.
type widgets struct {
	view *view
	// problems and status are the rows at the bottom.
	problems, status *bar
	sections         *tview.Pages
	// chats has the list and the open chat, or one of them.
	chats, listed, opened *tview.Flex
	tabs, divider, empty  *bar
	search                *tview.InputField
	table                 *tview.Table
	history               *history
	// reading has the history, and over it the picture open.
	reading            *tview.Pages
	picture            *pictureView
	stickerSet         *setView
	pickerView         *pickerView
	pickerEdge         *bar
	asked              *dialogView
	prompt, files      *bar
	waiting            *bar
	refused            *bar
	settings, accounts *menu
	helpPage           *tview.TextView
	panelView          *panelView
	// arranged is how chats was laid out last.
	arranged arrangement
	// pictureOpen, setOpen and dialogOpen are whether their pages show.
	pictureOpen, setOpen, dialogOpen bool
	// pickerOver is whether the picker's does: it may have a column.
	pickerOver bool
}

// arrangement is what the layout of the chats depends on.
type arrangement struct {
	w                    int
	narrow, inChat, open bool
	searching            bool
	composer             *tview.TextArea
	composerRows         int
	filesRows            int
	// queued has a line that tells of the messages sent later.
	queued bool
	// docked has the picker in a column of its own.
	docked bool
}

// view is the whole screen. Its frame starts with the state: see refresh.
type view struct {
	*tview.Flex
	a *App
	// lines wrapped of what is told, for the frame drawn.
	problem []line
}

// build makes the widgets.
func (a *App) build() {
	title := newBar(inverse, func(w int) []line { return []line{a.titleLine(w)} })
	a.problems = newBar(failure, func(int) []line { return a.view.problem })
	a.status = newBar(plain, func(int) []line { return []line{a.statusLine()} })
	a.buildList()
	a.buildChat()
	a.buildLock()
	a.divider, a.pickerEdge = newDivider(), newDivider()
	a.empty = newBar(plain, func(int) []line {
		key := "cli.no_chat"
		switch {
		case a.session == nil && a.openErr != nil:
			return nil
		case a.session == nil:
			key = "history.loading"
		}
		return []line{styled(" "+a.catalog().T(key), dim)}
	})
	a.chats = tview.NewFlex()
	a.settings, a.accounts = a.newMenu(a.settingsPage()), a.newMenu(a.accountsPage())
	a.panelView = newPanelView(a)
	a.helpPage = tview.NewTextView().SetDynamicColors(true)
	a.helpPage.SetInputCapture(func(k *tcell.EventKey) *tcell.EventKey {
		if k.Key() == tcell.KeyEscape || k.Key() == tcell.KeyEnter || k.Key() == tcell.KeyRune && (k.Rune() == '?' || latin(k.Rune()) == 'q') {
			a.help = false
			return nil
		}
		return k
	})
	a.sections = tview.NewPages().
		AddPage("chats", a.chats, true, true).
		AddPage("settings", a.settings, true, false).
		AddPage("accounts", a.accounts, true, false).
		AddPage("help", a.helpPage, true, false).
		AddPage("lock", a.lock.page, true, false)
	a.view = &view{Flex: tview.NewFlex().SetDirection(tview.FlexRow), a: a}
	a.view.AddItem(title, 1, 0, false).AddItem(a.sections, 0, 1, true).
		AddItem(a.problems, 0, 0, false).AddItem(a.status, 1, 0, false)
	a.arrange(arrangement{})
	a.app.SetRoot(a.view, true)
	a.app.SetInputCapture(a.key)
	a.setFocus()
}

// newDivider is a line down a column.
func newDivider() *bar {
	return newBar(plain, func(int) []line {
		rows := make([]line, 512)
		for i := range rows {
			rows[i] = styled(string(tcell.RuneVLine), dim)
		}
		return rows
	})
}

// key takes the keys that work everywhere, and has the focus follow what the
// others do.
func (a *App) key(k *tcell.EventKey) *tcell.EventKey {
	switch k.Key() {
	case tcell.KeyCtrlC:
		a.stop()
		return nil
	case tcell.KeyCtrlR:
		a.retry()
		return nil
	case tcell.KeyF1:
		a.openPanel()
		a.setFocus()
		return nil
	case tcell.KeyF2:
		a.togglePicker()
		a.setFocus()
		return nil
	case tcell.KeyF3:
		a.openChatMenu()
		a.setFocus()
		return nil
	}
	a.toast = ""
	if handler := a.focus.InputHandler(); handler != nil {
		handler(k, func(tview.Primitive) {})
	}
	a.setFocus()
	return nil
}

func (a *App) stop() {
	if a.switching {
		a.tell(a.catalog().T("cli.protection_busy"))
		return
	}
	a.quit = true
	a.app.Stop()
}

// wantsFocus is the widget the keys go to by the client's state.
func (a *App) wantsFocus() tview.Primitive {
	switch {
	case a.panel != nil:
		return a.panelView.field
	case a.help:
		return a.helpPage
	case a.locked:
		return a.lock.field
	case a.screen == screenSettings:
		return a.settings.focus()
	case a.screen == screenAccounts:
		return a.accounts.focus()
	case a.session != nil && a.inChat && a.chat != nil:
		if a.dialog != nil {
			return a.asked
		}
		if a.set != nil {
			return a.stickerSet
		}
		if a.picker.open && a.picker.keys {
			return a.picker.field
		}
		if a.shown != nil {
			return a.picture
		}
		if a.refusal(a.catalog()) != "" {
			return a.history
		}
		return a.composer()
	case a.list.searching:
		return a.search
	}
	return a.table
}

// setFocus shows the section the state says, and has the keys go to its
// widget. It is not for a frame, which holds the application's lock.
func (a *App) setFocus() {
	if a.running {
		a.app.EnableMouse(!a.Preferences.Global().Terminal.NoMouse)
	}
	section := "chats"
	switch {
	case a.help:
		section = "help"
	case a.locked:
		section = "lock"
	case a.screen == screenSettings:
		section = "settings"
	case a.screen == screenAccounts:
		section = "accounts"
	}
	// turn has pages show others. They give the focus on by themselves, and
	// leave it with two at once: it is taken away before, and given anew below.
	turn := func(f func()) {
		a.app.SetFocus(nil)
		a.focus = nil
		f()
	}
	if front, _ := a.sections.GetFrontPage(); front != section {
		turn(func() { a.sections.SwitchToPage(section) })
	}
	over := func(name string, open bool, shown *bool) {
		if open == *shown {
			return
		}
		*shown = open
		turn(func() {
			if open {
				a.reading.ShowPage(name)
			} else {
				a.reading.HidePage(name)
			}
		})
	}
	over("picture", a.shown != nil, &a.pictureOpen)
	over("picker", a.picker.open && !a.picker.docked, &a.pickerOver)
	over("set", a.set != nil, &a.setOpen)
	over("dialog", a.dialog != nil, &a.dialogOpen)
	if p := a.wantsFocus(); p != a.focus {
		a.focus = p
		a.app.SetFocus(p)
	}
}

// Draw brings the widgets up to date and draws them.
func (v *view) Draw(screen tcell.Screen) {
	a, l := v.a, v.a.catalog()
	x, y, w, h := v.GetRect()
	if w < minWidth || h < minHeight {
		put(screen, x, y, w, styled(l.T("cli.small"), plain), plain)
		screen.HideCursor()
		return
	}
	c, ok := screen.(canvas)
	a.graphics, a.sixel = ok && c.Graphics(), ok && c.Sixel()
	a.pictures.on(screen, a.Preferences.Global().Terminal.PicturesInBlocks)
	a.refresh(w, h, l)
	a.waving, a.counting = false, false
	// The one of a field that has the keys no more: the help shows none.
	screen.HideCursor()
	v.Flex.Draw(screen)
	// tview draws what has the keys last, and the line of the keys tells of it.
	a.status.Draw(screen)
	a.drawComposed(screen)
	if a.composerShown() && a.focus == a.arranged.composer && a.attachedTo().keys {
		screen.HideCursor()
	}
	if a.panel != nil {
		// Under the title, over the keys.
		a.panelView.draw(screen, image.Rect(x, y+1, x+w, y+h-1))
	}
	a.holdReels()
	a.pictures.restReels()
	a.drawDust(screen)
	a.moveOn(motionStep)
	if a.waving {
		time.AfterFunc(frameTime, a.Changed)
	}
	if a.counting && !a.ticking {
		a.ticking = true
		time.AfterFunc(time.Second, func() { a.later(func() { a.ticking = false }); a.Changed() })
	}
	if a.wantsFocus() != a.focus || (a.shown != nil) != a.pictureOpen || (a.set != nil) != a.setOpen || (a.picker.open && !a.picker.docked) != a.pickerOver || (a.dialog != nil) != a.dialogOpen {
		// What the store told changed where the keys go, as the right to
		// write in the chat.
		a.later(a.setFocus)
	}
}

// HasFocus implements tview.Primitive: the panel is over the view, not in it, and
// the search of the picker is drawn by it.
func (v *view) HasFocus() bool {
	return v.a.panel != nil || v.a.picker.field.HasFocus() || v.Flex.HasFocus()
}

// PasteHandler implements tview.Primitive.
func (v *view) PasteHandler() func(string, func(tview.Primitive)) {
	if v.a.panel != nil {
		return v.a.panelView.field.PasteHandler()
	}
	into := v.Flex.PasteHandler()
	if v.a.picker.field.HasFocus() {
		into = v.a.picker.field.PasteHandler()
	}
	return func(text string, focus func(tview.Primitive)) {
		// Files go with what is written wherever the keys are: they are dropped
		// on the terminal, not on the field.
		if v.a.composerShown() && v.a.dialog == nil {
			if v.a.attachPasted(text) {
				v.a.setFocus()
				return
			}
			v.a.attachedTo().keys = false
		}
		into(text, focus)
	}
}

// refresh gives the widgets what the client and its store have now.
func (a *App) refresh(w, h int, l localization.Catalog) {
	if a.toast != "" && !a.Now().Before(a.toastUntil) {
		a.toast = ""
	}
	if a.changed.Swap(false) {
		a.tellStore()
	}
	a.watchStorageChannel(l)
	if a.session != nil {
		if s, ok := a.session.Store.(model.SendFailureSource); ok {
			if failed, ok := s.TakeSendFailure(); ok {
				switch {
				case failed.TooSoon:
					a.tell(l.T("schedule.invalid"))
				case failed.NoFFprobe:
					a.tell(l.T("composer.send_no_ffprobe"))
				case failed.AsFile:
					a.tell(l.T("composer.sent_as_file"))
				default:
					a.tell(l.T("composer.send_failed") + ": " + failed.Text)
				}
			}
		}
	}
	a.view.problem = nil
	if problem := a.problem(l); problem != "" {
		for _, row := range terminal.Wrap(terminal.CleanLine(problem)+" · Ctrl+R — "+l.T("connection.retry"), w-2) {
			if len(a.view.problem) < h/3 {
				a.view.problem = append(a.view.problem, styled(" "+row, failure))
			}
		}
	}
	a.view.ResizeItem(a.problems, len(a.view.problem), 0)

	narrow := w < bothWidth
	switch {
	case a.help:
		a.helpPage.SetText(helpText(l))
	case a.locked:
		a.refreshLock(w, h-2-len(a.view.problem), l)
	case a.screen == screenSettings:
		a.settings.refresh(l, w, h)
	case a.screen == screenAccounts:
		a.accounts.refresh(l, w, h)
	default:
		if a.session != nil {
			// The title, the folders, the keys, and what is told.
			a.list.rows, a.list.width = h-3-len(a.view.problem), w
			if !narrow {
				a.list.width = listWidth(w)
			}
			a.syncSecrets()
			a.syncQueue()
			a.refreshList(l)
		}
		n := arrangement{w: w, narrow: narrow, searching: a.list.searching || a.search.GetText() != ""}
		if n.open = a.session != nil && a.chat != nil; n.open {
			n.inChat = a.inChat
			chatWidth := w
			if !narrow {
				chatWidth -= listWidth(w) + 1
			}
			if a.picker.docked = !narrow && a.docksPicker(w); a.picker.open && !a.composerShown() {
				a.closePicker()
			} else if n.docked = a.picker.open && a.picker.docked; n.docked {
				chatWidth -= pickerWidth + 1
			}
			if n.composer, n.composerRows = a.refreshComposer(chatWidth, h, l); n.composer != nil {
				n.filesRows = a.layFiles(chatWidth-2, h)
				n.queued = a.chat.queue == nil && a.chat.private == nil && a.queue.chat == a.chat.chat.ID && len(a.queue.items) > 0
			}
		}
		if n != a.arranged {
			a.arrange(n)
		}
	}
	if a.screen != screenChats || a.help || narrow && !a.inChat {
		// The chat is out of sight: a store need not follow it.
		a.watch(0)
	}
}

func listWidth(w int) int { return min(max(w*35/100, 28), 44) }

// arrange lays the list and the open chat out.
func (a *App) arrange(n arrangement) {
	a.arranged = n
	a.listed.Clear()
	if n.searching {
		a.listed.AddItem(a.search, 1, 0, false)
	} else {
		a.listed.AddItem(a.tabs, 1, 0, false)
	}
	a.listed.AddItem(a.table, 0, 1, true)
	a.opened.Clear()
	if n.open {
		a.opened.AddItem(a.reading, 0, 1, true)
		if n.composer == nil {
			a.opened.AddItem(a.refused, n.composerRows, 0, false)
		} else {
			if n.queued {
				a.opened.AddItem(a.waiting, 1, 0, false)
			}
			if n.filesRows > 0 {
				a.opened.AddItem(tview.NewFlex().AddItem(nil, 2, 0, false).AddItem(a.files, 0, 1, false), n.filesRows, 0, false)
			}
			a.opened.AddItem(tview.NewFlex().AddItem(a.prompt, 2, 0, false).AddItem(n.composer, 0, 1, true), n.composerRows, 0, false)
		}
	} else {
		a.opened.AddItem(a.empty, 0, 1, false)
	}
	a.chats.Clear()
	switch {
	case !n.narrow:
		a.chats.AddItem(a.listed, listWidth(n.w), 0, true).AddItem(a.divider, 1, 0, false).AddItem(a.opened, 0, 1, false)
		if n.docked {
			a.chats.AddItem(a.pickerEdge, 1, 0, false).AddItem(a.pickerView, pickerWidth, 0, false)
		}
	case n.inChat || a.session == nil:
		a.chats.AddItem(a.opened, 0, 1, true)
	default:
		a.chats.AddItem(a.listed, 0, 1, true)
	}
}

func (a *App) watch(chat int64) {
	if a.session == nil {
		return
	}
	if w, ok := a.session.Store.(model.ChatWatcher); ok {
		w.WatchChat(a, chat)
	}
}

// titleLine is the first row: the client, its account, its mode.
func (a *App) titleLine(w int) line {
	l := a.catalog()
	left := " " + l.T("app.title")
	if a.session != nil {
		if name := a.session.Store.Me().Name(); name != "" {
			left += " · " + terminal.CleanLine(name)
		}
	}
	right := ""
	if a.Demo {
		right += l.T("cli.demo") + " "
	}
	if a.ReadOnly {
		right += l.T("cli.read_only") + " "
	}
	left = terminal.Cut(left, w-terminal.Width(right)-1)
	return line{{left, inverse.Bold(true)}, {repeat(" ", w-terminal.Width(left)-terminal.Width(right)) + right, inverse}}
}

// statusLine is the last row: a notice, or the keys.
func (a *App) statusLine() line {
	if a.toast != "" {
		return styled(" "+terminal.CleanLine(a.toast), warning.Bold(true))
	}
	hint := "cli.hint_list"
	switch {
	case a.panel != nil:
		hint = "cli.hint_panel"
	case a.help:
		hint = "cli.hint_help"
	case a.locked && !a.Protection.State().Available:
		hint = "cli.hint_lock_retry"
	case a.locked:
		hint = "cli.hint_lock"
	case a.screen == screenSettings && a.settings.asking != nil:
		hint = "cli.hint_question"
	case a.screen == screenSettings && a.settings.top().filtered:
		hint = "cli.hint_find"
	case a.screen == screenSettings:
		hint = "cli.hint_settings"
	case a.screen == screenAccounts:
		hint = "cli.hint_accounts"
	case !a.inChat && a.list.global.on:
		hint = "cli.hint_global"
		if status := a.searchStatus(a.catalog()); status != "" {
			return styled(" "+terminal.CleanLine(status), warning)
		}
	case !a.inChat && a.list.searching:
		hint = "cli.hint_search"
	case a.inChat && a.dialog != nil:
		hint = "cli.hint_dialog"
		if d := a.dialog; d.at < len(d.rows) && d.rows[d.at].step != nil {
			hint = "cli.hint_step"
			if d.rows[d.at].digit != nil {
				hint = "cli.hint_when"
			}
		}
	case a.inChat && a.set != nil:
		hint = "cli.hint_set"
	case a.inChat && a.picker.open && a.picker.keys:
		hint = "cli.hint_picker"
	case a.inChat && a.shown != nil:
		hint = "cli.hint_picture"
		if a.shown.timed {
			hint = "cli.hint_help"
			break
		}
		if a.playsOutside(a.shown.message()) {
			hint = "cli.hint_picture_player"
		} else if a.View == nil {
			hint = "cli.hint_picture_only"
		}
	case a.inChat:
		hint = "cli.hint_chat"
		if a.chat != nil {
			switch {
			case a.chat.queue != nil && a.chat.selected != 0:
				return styled(" "+a.catalog().T("cli.hint_queued"), dim)
			case a.chat.queue != nil:
				hint = "cli.hint_queue"
			case a.chat.private != nil:
				hint = "cli.hint_secret"
			}
			if a.composerShown() && a.chat.selected == 0 {
				if f := a.attachedTo(); f.keys {
					hint = "cli.hint_files"
					if f.choosesWay() {
						hint = "cli.hint_files_way"
					}
				} else if len(f.files) > 0 {
					hint = "cli.hint_attached"
				}
			}
			if k, ok := a.chat.chosenLink(); ok {
				key := "cli.link_open"
				if a.hasDraft() {
					// Enter sends what is written.
					key = "cli.link"
				}
				return line{{" " + a.catalog().T(key) + " ", dim}, {terminal.CleanLine(k.url), link}}
			}
			if _, r, ok := a.chat.chosenReaction(); ok {
				return a.reactionHint(r)
			}
			if m, ok := a.chat.part(a.chat.selected); ok && a.setOf(m) != nil {
				key := "Enter"
				if a.hasDraft() {
					key = "Ctrl+O"
				}
				return styled(" "+a.catalog().Format("cli.hint_sticker", map[string]string{"key": key}), dim)
			}
			if _, stops, stop := a.chat.chosenStops(); manyStops(stops, stop) {
				hint = "cli.hint_album"
			}
		}
	}
	return styled(" "+a.catalog().T(hint), dim)
}

// helpText is the keys, in tview's tags.
func helpText(l localization.Catalog) string {
	rows := [][2]string{
		{"", "cli.help_everywhere"},
		{"F1", "cli.help_panel"}, {"F2", "cli.help_picker"}, {"F3", "cli.help_menu"}, {"Esc", "cli.help_back"}, {"Ctrl+R", "cli.help_retry"}, {"Ctrl+C", "cli.help_quit"},
		{"", "cli.help_chats"},
		{"↑ ↓", "cli.help_move"}, {"Enter →", "cli.help_open"}, {"Tab Shift+Tab", "cli.help_folder"},
		{"/", "cli.help_search"}, {"//", "cli.help_global"}, {"s", "cli.help_settings"}, {"a", "cli.help_accounts"}, {"?", "cli.help_title"}, {"q", "cli.help_quit"},
		{"", "cli.help_chat"},
		{"Enter", "cli.help_send"}, {"Alt+Enter Ctrl+J", "cli.help_newline"}, {"↑ ↓", "cli.help_move"}, {"← →", "cli.help_album"}, {"←", "cli.help_files"},
		{"Ctrl+↑ Ctrl+↓", "cli.help_scroll"}, {"PgUp PgDn", "cli.help_page"}, {"Ctrl+E", "cli.help_end"},
		{"Ctrl+T", "cli.help_later"}, {"Ctrl+O", "cli.help_viewer"}, {"Ctrl+P", "cli.help_spoiler"},
		{"", "cli.help_picture"},
		{"← →", "cli.help_picture_step"}, {"Ctrl+O", "cli.help_picture_window"},
		{"", "cli.help_mouse"},
		{l.T("cli.mouse_click"), "cli.help_click"}, {l.T("cli.mouse_wheel"), "cli.help_wheel"}, {"Shift", "cli.help_shift"},
	}
	out := ""
	for _, row := range rows {
		if row[0] == "" {
			out += " [::b]" + tview.Escape(l.T(row[1])) + "[::-]\n"
			continue
		}
		out += "   [teal]" + row[0] + repeat(" ", 18-terminal.Width(row[0])) + "[-]" + tview.Escape(l.T(row[1])) + "\n"
	}
	return out
}
