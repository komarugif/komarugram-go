// SPDX-License-Identifier: Unlicense OR MIT

// Package cli is the messenger in a terminal: the list of chats, a chat's
// history with a field to write in, and the settings, all but those of the
// windows alone, drawn full-screen. It shows a model.Store, as the windows of
// package ui do; what connects accounts and opens windows is given to it
// (cmd/cli).
//
// It is made of tview's widgets, but for a chat's history (chatView), whose
// pages come above what is read. All its state belongs to one goroutine,
// Run's: a frame asks the store for what it shows and gives it to the widgets
// (view.Draw). What a store tells of comes through Changed, and work that
// takes time is done aside and brings its end back with do.
package cli

import (
	"context"
	"errors"
	"log"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/extplayer"
	"komarugram/internal/messenger/filters"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/messenger/security"
	"komarugram/internal/messenger/storeprefs"
	"komarugram/internal/traffic"
	"komarugram/pkg/player"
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
	// Asked, if set, is closed when the messenger with windows wants the
	// account, which is to be closed then.
	Asked <-chan struct{}
	// SiteBrowser, if set, reports whether there is a browser of the Mini Apps
	// to open a site in, as OpenSite does.
	SiteBrowser func() bool
	OpenSite    func(link string)
	// Close stops the account, and waits for it.
	Close func()
	// player plays its videos outside, nil until one is.
	player *extplayer.Driver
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
	// Protection is that of the local data, nil for none. Where they are
	// locked, the client asks the master password for it before all else.
	// Unlocked then reads the accounts, and tells which of them to open; its
	// error ends the client.
	Protection *security.Manager
	Unlocked   func() (accounts []Account, id string, err error)
	// OpenURL opens an address in the user's browser. It may take a while.
	OpenURL func(target string) error
	// View shows m, one of the known messages of its chat, in the media
	// viewer's window; nil for a client without one, whose videos all play in
	// the external player. Viewable tells whether m is to be opened, by itself
	// when nil.
	View     func(store Store, m model.Message, known []model.Message) error
	Viewable func(m model.Message) bool
	// CloseViews closes the windows View opened; nil for none.
	CloseViews func()
	// Display reports whether windows of other programs can open; nil has them
	// open.
	Display func() bool
	// Proxies are those the account connects through, nil for none to choose
	// from, and Ping measures the time of a connection through one, directly
	// for nil; it is nil where there is nothing to measure.
	Proxies *proxy.Store
	Ping    func(ctx context.Context, p *proxy.Proxy) (time.Duration, error)
	// Storage is what the clients keep on the disk; nil has the store of the
	// account asked.
	Storage model.StorageService
	// ReadOnly has nothing sent, whatever the store would do.
	ReadOnly bool
	Demo     bool
	Now      func() time.Time
}

// errTaken is why an account is not open once the messenger with windows has
// taken it.
var errTaken = errors.New("the account was taken by the messenger with windows")

// ErrNotPlayed is what View returns for a video the viewer cannot play, which the
// external player may.
var ErrNotPlayed = errors.New("the viewer does not play this video")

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
	// opening is set meanwhile: another is not opened over it. account is
	// the one opened last.
	opening     bool
	account     string
	unsubscribe func()

	// locked is set until the local data are unlocked, and failure is what
	// ended the client.
	locked  bool
	lock    lockForm
	failure error

	screen screen
	help   bool
	// inChat is set while the keys go to the open chat, not to the list.
	inChat bool
	list   chatList
	chat   *chatView
	// views keep where each chat was left, and composers what is written in
	// it, for as long as the account is open.
	views     map[int64]*chatView
	composers map[int64]*tview.TextArea
	attached  map[int64]*attached
	// players are the external players installed, but for a test's, and play has
	// one play a message.
	players  func(custom map[player.Kind]string) []player.Kind
	play     func(d *extplayer.Driver, m model.Message, kind player.Kind, path string, report func(error))
	filter   *filters.Filter
	pictures pictures
	stickers stickers
	films    films
	// film has a GIF or a sticker ready to be decoded until release: decode,
	// but in tests.
	film func(filmSource) (open openFilm, release func(), err error)
	// marked are the custom emoji in texts of one line, by their marks.
	marked []emojiAt
	// graphics is whether the terminal shows pictures in pixels, and sixel
	// whether it does so by sixels.
	graphics, sixel bool
	// shown is the picture open over the chat, nil for none.
	shown *shownPicture
	// set is the set of stickers open over it, nil for none, and stopped the
	// steps the stickers of sets were left at.
	set     *shownSet
	stopped map[string]int
	// picker is that of the emoji, the stickers and the GIFs, and composed are
	// the custom emoji put in the fields, by their marks.
	picker   picker
	composed []emojiAt
	// dialog is the question asked over the chat, nil for none.
	dialog *dialog
	// queue is the messages sent later of the open chat, and secrets the secret
	// chats of the account.
	queue   queued
	secrets secrets
	// panel is the panel of commands over everything, nil while it is closed,
	// and asleep is set while a page is made for its rows alone, which then asks
	// nothing of Telegram or of the disk.
	panel  *panel
	asleep bool

	app *tview.Application
	widgets
	// focus is the widget the keys go to.
	focus tview.Primitive
	// later has f run by Run's goroutine once it is done with what it does
	// now, with a frame after.
	later func(f func())
	// synced is later for what was read because the store told of a change,
	// which nobody asked for.
	synced func(f func())

	toast      string
	toastUntil time.Time
	// focused is whether the terminal has the keyboard, as far as it tells:
	// out of sight nothing is read.
	focused bool
	told    atomic.Bool
	// changed is set once the settings are, here or in another client: the
	// store is told of it before the next frame.
	changed atomic.Bool
	// dragged is the field a button is held in, and running is set once the
	// screen is there to ask for the mouse.
	dragged *tview.TextArea
	running bool
	quit    bool
	// choosing is set while a channel for Local Premium's lists is looked for
	// or chosen: that there is none is no news then.
	choosing bool
	// demoMeter is the traffic of the demo.
	demoMeter *traffic.Meter
	// switching is set while the local data are encrypted or decrypted, which
	// the client is not to be left in the middle of.
	switching bool

	wake   chan struct{}
	dust   dust
	motion motion
	// waving is set by a frame with a wave in it, which has another follow.
	waving bool
	// counting is set by a frame with a time that runs out, which changes each
	// second, and ticking while the next is on its way.
	counting, ticking bool
}

// New returns the client, with account id to be opened by Run: the one
// Unlocked tells, where the local data are locked.
func New(o Options, id string) *App {
	a := newApp(o, nil)
	a.start(id)
	return a
}

func (a *App) start(id string) {
	if a.Protection != nil && !a.Protection.State().Unlocked {
		a.locked = true
		a.setFocus()
		return
	}
	a.open(id)
}

// newApp is the client without an account yet. later is App.later, nil for
// the application's.
func newApp(o Options, later func(func())) *App {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Viewable == nil {
		o.Viewable = model.Message.Viewable
	}
	a := &App{Options: o, ctx: context.Background(), views: map[int64]*chatView{}, composers: map[int64]*tview.TextArea{}, attached: map[int64]*attached{}, players: player.Installed, play: playFromStart, stopped: map[string]int{}, picker: newPicker(),
		focused: true, wake: make(chan struct{}, 1), dust: newDust(), motion: newMotion(), app: tview.NewApplication(), pictures: newPictures()}
	a.film = a.decode
	if a.later = later; later == nil {
		a.later = func(f func()) { go a.app.QueueUpdateDraw(f) }
	}
	a.synced = a.later
	a.build()
	settings := o.Preferences.Subscribe(func() {
		a.changed.Store(true)
		a.Changed()
	})
	proxies := func() {}
	if o.Proxies != nil {
		proxies = o.Proxies.Subscribe(a.Changed)
	}
	a.unsubscribe = func() { settings(); proxies() }
	return a
}

// Changed has the client draw again. Any goroutine may call it.
func (a *App) Changed() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// Focused tells whether the terminal has the keyboard. Any goroutine may
// call it.
func (a *App) Focused(on bool) {
	a.told.Store(on)
	a.later(func() {
		// The last told, in whatever order these run.
		on := a.told.Load()
		a.focused = on
		if a.session != nil {
			if g, ok := a.session.Store.(model.GhostStore); ok {
				g.SetOnline(on)
			}
		}
	})
}

// Run shows the client on screen, which is ready to be drawn on, until the
// user quits or ctx ends. It gives the screen back.
func (a *App) Run(ctx context.Context, screen tcell.Screen) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.ctx = ctx
	defer a.close()
	defer a.stickers.close()
	defer a.films.close()
	a.app.SetScreen(screen).EnablePaste(true)
	a.running = true
	a.setFocus()
	go func() {
		defer crash.Recover("terminal frames", nil)
		a.drawChanges(ctx)
	}()
	if err := a.app.Run(); err != nil {
		return err
	}
	return a.failure
}

// drawChanges draws what the store tells of, and as the times of the list
// grow old, until ctx ends, which ends the client.
func (a *App) drawChanges(ctx context.Context) {
	old := time.NewTicker(30 * time.Second)
	defer old.Stop()
	for {
		select {
		case <-a.wake:
		case <-old.C:
		case <-a.motion.due:
			a.app.QueueUpdate(a.move)
			continue
		case <-ctx.Done():
			a.app.Stop()
			return
		}
		a.app.QueueUpdateDraw(func() {})
		time.Sleep(frameTime)
	}
}

// close lets go of the account.
func (a *App) close() {
	a.unsubscribe()
	if s := a.session; s != nil {
		a.leavePrivate()
		a.session = nil
		a.leave(s)
	}
}

// leave stops s.
func (a *App) leave(s *Session) {
	if o, ok := s.Store.(interface{ TellOffline() }); ok {
		o.TellOffline()
	}
	if s.player != nil {
		// It reads the store.
		s.player.Close()
	}
	if s.Close != nil {
		s.Close()
	}
}

// do runs work aside, and then what it returned with the client's state, or
// failed when it panicked.
func (a *App) do(what string, failed func(error), work func() func()) {
	if !a.asleep {
		doThen(a.later, what, failed, work)
	}
}

// doThen is do with what runs the end of it.
func doThen(then func(func()), what string, failed func(error), work func() func()) {
	go func() {
		var after func()
		defer func() {
			if after != nil {
				then(after)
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
	if id != a.account {
		clear(a.composers)
		clear(a.attached)
	}
	a.opening, a.account = true, id
	old := a.session
	a.forget()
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
			if ctx := a.ctx; s.Asked != nil {
				go func() {
					defer crash.Recover("account asked for", nil)
					select {
					case <-s.Asked:
						a.later(func() { a.giveUp(s) })
					case <-ctx.Done():
					}
				}()
			}
		}
	})
}

// forget drops what is shown of the account. What was written in its chats
// stays, for when it is opened again.
func (a *App) forget() {
	// What a page has is of the account, which it may yet change as it closes.
	a.settings.reset()
	if a.session != nil {
		a.leavePrivate()
	}
	a.queue, a.secrets = queued{}, secrets{}
	a.session, a.openErr, a.chat, a.inChat, a.list = nil, nil, nil, false, chatList{}
	a.search.SetText("")
	a.shown, a.set, a.dragged, a.dialog, a.panel = nil, nil, nil, nil, nil
	a.closePicker()
	a.picker = picker{field: a.picker.field, filling: map[int64]bool{}, version: a.picker.version + 1, asked: a.picker.asked}
	a.pictures.dropAll()
	a.marked = nil
	clear(a.views)
	clear(a.stopped)
}

// giveUp closes s, which the messenger with windows asked for: the user is at
// its window. Asked to retry, the client takes the account again.
func (a *App) giveUp(s *Session) {
	if a.session != s {
		return
	}
	a.forget()
	a.opening = true
	left := func(err error) { a.opening, a.openErr = false, err }
	a.do("give the account up", left, func() func() {
		a.leave(s)
		return func() { left(errTaken) }
	})
	a.setFocus()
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
	time.AfterFunc(toastTime, a.Changed)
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

// problem is what keeps the account from Telegram, "" for nothing.
func (a *App) problem(l localization.Catalog) string {
	if a.openErr != nil {
		if errors.Is(a.openErr, errTaken) {
			return l.T("cli.taken")
		}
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
		case errors.Is(err, security.ErrChanged):
			return l.T("connection.title") + ". " + l.T("cli.protection_changed")
		case err != nil:
			return l.T("connection.title") + ": " + err.Error()
		}
	}
	return ""
}

// retry connects again, or loads again what did not load.
func (a *App) retry() {
	if a.locked && !a.lock.busy {
		// What kept the TPM away may be mended.
		a.Protection.Recheck()
		return
	}
	if a.session == nil {
		if a.openErr != nil {
			a.open(a.account)
		}
		return
	}
	for key, p := range a.pictures.kept {
		if p.err != nil {
			a.pictures.drop(key)
		}
	}
	if s, ok := a.session.Store.(model.ConnectionSource); ok && s.ConnectionFailed() != nil {
		s.Reconnect()
		return
	}
	a.retryGlobal()
	if a.picker.open && a.picker.err != nil {
		a.fillPicker(false)
	}
	if a.set != nil && a.set.err != nil {
		a.loadSet(a.set)
	}
	if a.chat != nil {
		a.chat.retry(a.session.Store)
	}
}

// latin is the letter of a QWERTY keyboard on the key that types r in the
// Russian layout, or in the Ukrainian one, which has і for ы: the commands are
// keys, whatever the layout.
func latin(r rune) rune {
	const cyrillic, english = "йцукенгшщзфывапролдячсмитьіЙЦУКЕНГШЩЗФЫВАПРОЛДЯЧСМИТЬІ", "qwertyuiopasdfghjklzxcvbnmsQWERTYUIOPASDFGHJKLZXCVBNMS"
	i := 0
	for _, c := range cyrillic {
		if c == r {
			return rune(english[i])
		}
		i++
	}
	return r
}
