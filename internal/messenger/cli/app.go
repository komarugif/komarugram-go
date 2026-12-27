// SPDX-License-Identifier: Unlicense OR MIT

// Package cli is the messenger in a terminal: the list of chats, a chat's
// history with a field to write in, and the settings, drawn full-screen. It
// shows a model.Store, as the windows of package ui do; what connects
// accounts and opens windows is given to it (cmd/cli).
//
// All its state belongs to one goroutine, Run's: Key changes it and Frame
// draws it. What a store tells of comes through Changed, and work that takes
// time is done aside and brings its end back with do.
package cli

import (
	"context"
	"errors"
	"log"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/filters"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/storeprefs"
	"komarugram/internal/terminal"
)

// Store is what the client needs of an account.
type Store interface {
	model.Store
	model.ConversationStore
	model.ComposerStore
}

// Session is an account that runs.
type Session struct {
	// ID is the account's.
	ID    string
	Store Store
	// Close stops the account, and waits for it.
	Close func()
}

// Account is one of the accounts there are to open.
type Account struct{ ID, Name string }

// Options are what the client is given.
type Options struct {
	Preferences *preferences.Store
	// Accounts are the accounts kept, and Open runs one of them, calling
	// changed, from any goroutine, whenever its store has something new.
	Accounts []Account
	Open     func(id string, changed func()) (*Session, error)
	// View shows m, one of the known messages of its chat, in the media
	// viewer's window; Viewable tells whether the viewer shows it.
	View     func(store Store, m model.Message, known []model.Message) error
	Viewable func(m model.Message) bool
	// SettingsBusy reports whether another client runs that would write its
	// own settings over a change; nil for never.
	SettingsBusy func() bool
	// ReadOnly has nothing sent, whatever the store would do.
	ReadOnly bool
	Demo     bool
	Now      func() time.Time
}

// ErrNoDisplay is what View returns where no window can open.
var ErrNoDisplay = errors.New("no display")

// toastTime is how long a notice stays.
const toastTime = 5 * time.Second

// frameTime is the least between two frames a store asks for: while an
// account loads, it asks for many.
const frameTime = 40 * time.Millisecond

type screen uint8

const (
	screenChats screen = iota
	screenSettings
	screenAccounts
)

// App is the client's interface.
type App struct {
	Options
	ctx context.Context
	// session is nil while an account is opened, openErr why it was not.
	session *Session
	openErr error
	// opening is set meanwhile: another is not opened over it.
	opening     bool
	unsubscribe func()

	screen screen
	help   bool
	// inChat is set while the keys go to the open chat, not to the list.
	inChat bool
	// narrow is set when there is room for the list or the chat alone.
	narrow bool
	list   chatList
	chat   *chatView
	// views keep where each chat was left, and editors what is written in
	// it, for as long as the account is open.
	views    map[int64]*chatView
	editors  map[int64]*editor
	settings menu
	accounts menu
	filter   *filters.Filter

	toast      string
	toastUntil time.Time
	// focused is whether the terminal has the keyboard, as far as it tells:
	// out of sight nothing is read.
	focused bool
	quit    bool

	wake  chan struct{}
	posts chan func()
}

// New returns the client, with account id to be opened by Run.
func New(o Options, id string) *App {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Viewable == nil {
		o.Viewable = func(model.Message) bool { return false }
	}
	a := &App{Options: o, ctx: context.Background(), views: map[int64]*chatView{}, editors: map[int64]*editor{}, focused: true,
		wake: make(chan struct{}, 1), posts: make(chan func(), 16)}
	a.unsubscribe = o.Preferences.Subscribe(a.Changed)
	a.open(id)
	return a
}

// Changed has the client draw again. Any goroutine may call it.
func (a *App) Changed() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// Run shows the client in t until the user quits, the terminal goes away or
// ctx ends.
func (a *App) Run(ctx context.Context, t *terminal.Terminal) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.ctx = ctx
	defer a.close()
	screen := terminal.NewScreen(t)
	for !a.quit {
		w, h := t.Size()
		if err := screen.Draw(a.Frame(w, h)); err != nil {
			return err
		}
		drawn := time.Now()
		// The times of the list grow old, and a notice goes away.
		wait := time.NewTimer(a.nextFrame())
		select {
		case k, ok := <-t.Keys():
			if !ok {
				return nil
			}
			a.Key(k)
			// The keys that came together are drawn together.
			for more := true; more && !a.quit; {
				select {
				case k, ok := <-t.Keys():
					if !ok {
						return nil
					}
					a.Key(k)
				default:
					more = false
				}
			}
		case <-t.Resized():
			screen.Redraw()
		case f := <-a.posts:
			f()
		case <-a.wake:
			if left := frameTime - time.Since(drawn); left > 0 {
				time.Sleep(left)
			}
		case <-wait.C:
		case <-ctx.Done():
			a.quit = true
		}
		wait.Stop()
	}
	return nil
}

func (a *App) nextFrame() time.Duration {
	if a.toast != "" {
		return max(a.toastUntil.Sub(a.Now()), time.Millisecond)
	}
	return 30 * time.Second
}

// close lets go of the account.
func (a *App) close() {
	a.unsubscribe()
	if s := a.session; s != nil {
		a.session = nil
		a.leave(s)
	}
}

// leave stops s.
func (a *App) leave(s *Session) {
	if o, ok := s.Store.(interface{ TellOffline() }); ok {
		o.TellOffline()
	}
	if s.Close != nil {
		s.Close()
	}
}

// do runs work aside, and then what it returned with the client's state, or
// failed when it panicked.
func (a *App) do(what string, failed func(error), work func() func()) {
	go func() {
		var after func()
		defer func() {
			if after != nil {
				select {
				case a.posts <- after:
				case <-a.ctx.Done():
				}
			}
		}()
		defer crash.Recover(what, func(p *crash.Panic) { after = func() { failed(p) } })
		after = work()
	}()
}

// open runs account id in place of the one that runs.
func (a *App) open(id string) {
	if a.opening {
		return
	}
	a.opening = true
	old := a.session
	a.session, a.openErr, a.chat, a.inChat, a.list = nil, nil, nil, false, chatList{}
	clear(a.views)
	clear(a.editors)
	failed := func(err error) {
		log.Printf("open account: %v", err)
		a.opening, a.openErr = false, err
	}
	a.do("open account", failed, func() func() {
		if old != nil {
			a.leave(old)
		}
		s, err := a.Open(id, a.Changed)
		return func() {
			if err != nil {
				failed(err)
				return
			}
			a.opening, a.session = false, s
			storeprefs.RememberStorage(s.Store, a.Preferences, s.ID)
			a.tellStore()
		}
	})
}

// tellStore gives the store what the settings say, and whether the account
// is at the keyboard.
func (a *App) tellStore() {
	if a.session == nil {
		return
	}
	storeprefs.Tell(a.session.Store, a.Preferences, a.session.ID)
	if g, ok := a.session.Store.(model.GhostStore); ok {
		g.SetOnline(a.focused)
	}
}

func (a *App) tell(text string) {
	a.toast, a.toastUntil = text, a.Now().Add(toastTime)
}

func (a *App) catalog() localization.Catalog {
	language := a.Preferences.Global().Language
	if a.session != nil {
		if source, ok := a.session.Store.(interface{ RequestLanguagePack(string) }); ok {
			source.RequestLanguagePack(language)
		}
	}
	return localization.For(language)
}

func (a *App) accountID() string {
	if a.session == nil {
		return ""
	}
	return a.session.ID
}

// messageFilter hides what the settings ask to.
func (a *App) messageFilter() *filters.Filter {
	f := a.Preferences.VisibilityOf(a.accountID()).Filters
	if a.filter == nil || !a.filter.Same(f) {
		a.filter = filters.Compile(f)
	}
	return a.filter
}

// failure is what keeps the account from Telegram, "" for nothing.
func (a *App) failure(l localization.Catalog) string {
	if a.openErr != nil {
		return a.openErr.Error()
	}
	if a.session == nil {
		return ""
	}
	if s, ok := a.session.Store.(model.SessionSource); ok {
		if why := s.SessionEnded(); why != model.SessionAlive {
			title, text := l.SessionEnded(why)
			return title + ". " + text
		}
	}
	if s, ok := a.session.Store.(model.ConnectionSource); ok {
		err := s.ConnectionFailed()
		switch {
		case errors.Is(err, account.ErrInUse):
			return l.T("connection.title") + ". " + l.T("connection.in_use")
		case err != nil:
			return l.T("connection.title") + ": " + err.Error()
		}
	}
	return ""
}

// retry connects again, or loads again what did not load.
func (a *App) retry() {
	if a.session == nil {
		return
	}
	if s, ok := a.session.Store.(model.ConnectionSource); ok && s.ConnectionFailed() != nil {
		s.Reconnect()
		return
	}
	if a.chat != nil {
		a.chat.retry(a.session.Store)
	}
}

// latin is the letter of a QWERTY keyboard on the key that types r in the
// Russian layout: the commands are keys, whatever the layout.
func latin(r rune) rune {
	const russian, english = "йцукенгшщзфывапролдячсмитьЙЦУКЕНГШЩЗФЫВАПРОЛДЯЧСМИТЬ", "qwertyuiopasdfghjklzxcvbnmQWERTYUIOPASDFGHJKLZXCVBNM"
	i := 0
	for _, c := range russian {
		if c == r {
			return rune(english[i])
		}
		i++
	}
	return r
}

// Key takes a key pressed.
func (a *App) Key(k terminal.Key) {
	switch {
	case k.Code == terminal.FocusIn, k.Code == terminal.FocusOut:
		a.focused = k.Code == terminal.FocusIn
		if a.session != nil {
			if g, ok := a.session.Store.(model.GhostStore); ok {
				g.SetOnline(a.focused)
			}
		}
		return
	case k.Ctrl && (k.Rune == 'c' || k.Rune == 'q'):
		a.quit = true
		return
	case k.Ctrl && k.Rune == 'r':
		a.retry()
		return
	case k.Code == terminal.Function && k.Rune == 1:
		a.help = !a.help
		return
	}
	a.toast = ""
	switch {
	case a.help:
		if k.Code == terminal.Escape || k.Code == terminal.Enter || k.Rune == '?' || latin(k.Rune) == 'q' {
			a.help = false
		}
	case a.screen == screenSettings:
		a.menuKey(&a.settings, a.settingRows(a.catalog()), k)
	case a.screen == screenAccounts:
		a.menuKey(&a.accounts, a.accountRows(), k)
	case a.inChat && a.chat != nil:
		a.chatKey(k)
	default:
		a.listKey(k)
	}
}

// The least the screen draws in, and from what width the list and the chat
// are side by side.
const (
	minWidth, minHeight = 24, 8
	bothWidth           = 72
)

// Frame draws the client in w by h cells. It asks the store for what it
// shows, and for more of it.
func (a *App) Frame(w, h int) *terminal.Frame {
	f := terminal.NewFrame(w, h)
	l := a.catalog()
	if w < minWidth || h < minHeight {
		f.Put(0, 0, w, terminal.Text(l.T("cli.small"), terminal.Style{}), terminal.Style{})
		return f
	}
	if a.toast != "" && !a.Now().Before(a.toastUntil) {
		a.toast = ""
	}
	if a.session != nil {
		if s, ok := a.session.Store.(model.SendFailureSource); ok {
			if failure, ok := s.TakeSendFailure(); ok && !failure.AsFile {
				a.tell(l.T("composer.send_failed") + ": " + failure.Text)
			}
		}
	}
	a.narrow = w < bothWidth
	a.drawTitle(f, l)
	bottom := h - 1
	if problem := a.failure(l); problem != "" {
		lines := terminal.Wrap(terminal.CleanLine(problem)+" · Ctrl+R — "+l.T("connection.retry"), w-2)
		if room := h / 3; len(lines) > room {
			lines = lines[:room]
		}
		bottom -= len(lines)
		warning := terminal.Style{Color: terminal.Red}
		for i, line := range lines {
			f.Put(0, bottom+i, w, terminal.Text(" "+line, warning), warning)
		}
	}
	hint := "cli.hint_list"
	switch {
	case a.help:
		hint = "cli.hint_help"
		a.drawHelp(f, 1, bottom, l)
	case a.screen == screenSettings:
		hint = "cli.hint_settings"
		note := l.T("cli.settings_where")
		if a.Demo {
			note = ""
		}
		a.settings.draw(f, 1, bottom, l.T("settings.title"), note, a.settingRows(l))
	case a.screen == screenAccounts:
		hint = "cli.hint_accounts"
		a.accounts.draw(f, 1, bottom, l.T("cli.accounts"), "", a.accountRows())
	default:
		if a.inChat {
			hint = "cli.hint_chat"
		}
		a.drawChats(f, 1, bottom, l)
	}
	if a.screen != screenChats || a.help || a.narrow && !a.inChat {
		// The chat is out of sight: a store need not follow it.
		a.watch(0)
	}
	status, style := l.T(hint), terminal.Style{Dim: true}
	if a.toast != "" {
		status, style = terminal.CleanLine(a.toast), terminal.Style{Bold: true, Color: terminal.Yellow}
	}
	f.Put(0, h-1, w, terminal.Text(" "+status, style), style)
	return f
}

func (a *App) watch(chat int64) {
	if a.session == nil {
		return
	}
	if w, ok := a.session.Store.(model.ChatWatcher); ok {
		w.WatchChat(a, chat)
	}
}

// drawTitle draws the first row: the client, its account, its mode.
func (a *App) drawTitle(f *terminal.Frame, l localization.Catalog) {
	bar := terminal.Style{Reverse: true}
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
	rw := min(terminal.Width(right), f.W/2)
	f.Put(0, 0, f.W-rw, terminal.Text(left, terminal.Style{Reverse: true, Bold: true}), bar)
	f.Put(f.W-rw, 0, rw, terminal.Text(right, bar), bar)
}

// drawChats draws the list and the open chat from row top to before bottom,
// or the one of them the keys go to.
func (a *App) drawChats(f *terminal.Frame, top, bottom int, l localization.Catalog) {
	if a.session == nil {
		if a.openErr == nil {
			f.Put(1, top, f.W-1, terminal.Text(l.T("history.loading"), terminal.Style{Dim: true}), terminal.Style{})
		}
		return
	}
	if a.narrow {
		if a.inChat && a.chat != nil {
			a.drawChat(f, 0, top, f.W, bottom, l)
		} else {
			a.drawList(f, 0, top, f.W, bottom, l)
		}
		return
	}
	lw := min(max(f.W*35/100, 28), 44)
	a.drawList(f, 0, top, lw, bottom, l)
	for y := top; y < bottom; y++ {
		f.Put(lw, y, 1, terminal.Text("│", terminal.Style{Dim: true}), terminal.Style{})
	}
	if a.chat != nil {
		a.drawChat(f, lw+1, top, f.W-lw-1, bottom, l)
	} else {
		f.Put(lw+2, top, f.W-lw-2, terminal.Text(l.T("cli.no_chat"), terminal.Style{Dim: true}), terminal.Style{})
	}
}

// drawHelp draws the keys.
func (a *App) drawHelp(f *terminal.Frame, top, bottom int, l localization.Catalog) {
	rows := [][2]string{
		{"", "cli.help_chats"},
		{"↑ ↓", "cli.help_move"}, {"Enter →", "cli.help_open"}, {"Tab Shift+Tab", "cli.help_folder"},
		{"/", "cli.help_search"}, {"s", "cli.help_settings"}, {"a", "cli.help_accounts"}, {"q", "cli.help_quit"},
		{"", "cli.help_chat"},
		{"Enter", "cli.help_send"}, {"Alt+Enter Ctrl+J", "cli.help_newline"}, {"↑ ↓", "cli.help_move"},
		{"Ctrl+↑ Ctrl+↓", "cli.help_scroll"}, {"PgUp PgDn", "cli.help_page"}, {"Ctrl+E", "cli.help_end"},
		{"Ctrl+O", "cli.help_viewer"}, {"Ctrl+P", "cli.help_spoiler"},
		{"", "cli.help_everywhere"},
		{"Esc", "cli.help_back"}, {"Ctrl+R", "cli.help_retry"}, {"F1", "cli.help_title"}, {"Ctrl+C", "cli.help_quit"},
	}
	for i, row := range rows {
		y := top + i
		if y >= bottom {
			return
		}
		if row[0] == "" {
			f.Put(1, y, f.W-1, terminal.Text(l.T(row[1]), terminal.Style{Bold: true}), terminal.Style{})
			continue
		}
		f.Put(3, y, 18, terminal.Text(row[0], terminal.Style{Color: terminal.Cyan}), terminal.Style{})
		f.Put(21, y, f.W-21, terminal.Text(l.T(row[1]), terminal.Style{}), terminal.Style{})
	}
}
