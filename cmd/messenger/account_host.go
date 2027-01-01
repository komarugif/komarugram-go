// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"log"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/io/system"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/telegram/updates/hook"
	"golang.org/x/sync/errgroup"

	"komarugram/internal/appwindow"
	"komarugram/internal/crash"
	"komarugram/internal/diagnostics"
	"komarugram/internal/keylock"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/favicons"
	"komarugram/internal/messenger/install"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/login"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/peerbadges"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/security"
	"komarugram/internal/messenger/storage"
	"komarugram/internal/messenger/tgstore"
	"komarugram/internal/messenger/ui"
	"komarugram/internal/miniappprefs"
	"komarugram/internal/notify"
	"komarugram/pkg/program"
)

// logOutTimeout bounds how long leaving an account waits for Telegram
// before deleting the local data anyway; the tests reach none.
var logOutTimeout = 30 * time.Second

// accountWindows is the process-wide account/window registry. UI windows only
// depend on model.Accounts, which keeps this lifecycle concern out of widgets.
//
// The process starts with one window that knows no account yet (see
// startSpec): it unlocks local data if it is protected, reads the accounts
// and adds those given with -tdata, and then becomes the window of one of
// them, or signs in to a new one.
type accountWindows struct {
	storage storage.Service
	// storageLocks keep an account, by its id, from being opened, removed or
	// cleared at once.
	storageLocks keylock.Locks
	// sweeper removes the media the settings say are not to be kept.
	sweeper storage.Sweeper
	mu      sync.Mutex
	process *appwindow.Host
	// takeTurns has the accounts, and a sign-in, take turns in one window,
	// window, where the client has one: on Android and in a browser. The
	// account that leaves it runs on, as one closed to the tray does.
	takeTurns bool
	window    *appwindow.Window
	// replace is process.Replace, for the tests to see what comes next.
	replace func(*appwindow.Window, appwindow.Spec)
	options appwindow.Options
	manager *account.Manager
	// proxies are the proxies the user keeps, and the one in use.
	proxies    *proxy.Store
	peerBadges *peerbadges.Registry
	// favicons are the icons of the trusted sites the settings list.
	favicons    *favicons.Store
	security    *security.Manager
	preferences *preferences.Store
	miniapps    *miniappprefs.Settings
	// imports are the archives given on the command line, added by start.
	imports []*account.TData
	// relaunch is the installed program to start when this process ends:
	// the sign-in installed it, and quit for it.
	relaunch string
	// startMu serializes start, which runs once it has succeeded.
	startMu  sync.Mutex
	started  bool
	accounts map[string]*account.Account
	order    []string
	// cards are what is known about each account without connecting to it,
	// and photos their decoded avatars. Until cardsLoaded they have not been
	// read for every account.
	cards       map[string]account.Card
	photos      map[string]image.Image
	cardsLoaded bool
	windows     map[string]*appwindow.Window
	opening     map[string]bool
	// leaving are the accounts being logged out of, and closed the channels
	// their windows close when they are gone.
	leaving     map[string]bool
	closed      map[string]chan struct{}
	subscribers map[uint64]func()
	nextID      uint64
	// signIn is the window adding an account, nil if there is none.
	signIn        *appwindow.Window
	signInOpening bool
	// sessions are the running accounts, with or without a window.
	sessions map[string]*accountSession
	// tray, if set, lets a closed window leave its account running in the
	// background while the icon is shown. quitting stops every account.
	tray     interface{ Available() bool }
	notifier notify.Notifier
	// clicked is the notification that an account is to open its chat of,
	// once it runs.
	clicked startNotice
	// unread counts the unread chats for a browser's page, and has Android's
	// notifications of read ones taken away; nil elsewhere.
	unread *unreadCounter
	// media are the desktop's media controls, nil where there are none.
	media    *ui.MediaControls
	quitting bool
	// readOnly has the accounts tell Telegram nothing (-read-only).
	readOnly bool
}

func newAccountWindows(process *appwindow.Host, options appwindow.Options, manager *account.Manager, proxies *proxy.Store, protection *security.Manager, preferences *preferences.Store, miniapps *miniappprefs.Settings, imports []*account.TData) *accountWindows {
	if proxies == nil {
		proxies = proxy.NewStore("", nil)
	}
	return &accountWindows{
		takeTurns: oneWindow, replace: process.Replace,
		process: process, options: options, manager: manager, proxies: proxies, security: protection,
		preferences: preferences, miniapps: miniapps, imports: imports,
		accounts: make(map[string]*account.Account),
		cards:    make(map[string]account.Card), photos: make(map[string]image.Image),
		windows: make(map[string]*appwindow.Window), opening: make(map[string]bool),
		leaving: make(map[string]bool), closed: make(map[string]chan struct{}),
		subscribers: make(map[uint64]func()),
		sessions:    make(map[string]*accountSession),
	}
}

// start reads the accounts, which protected data allows only once unlocked,
// and adds those of the -tdata archives, asking with offer first whether to
// protect local data if any of them is new. It returns the accounts added.
func (h *accountWindows) start(ctx context.Context, offer func(context.Context) error) ([]*account.Account, error) {
	h.startMu.Lock()
	defer h.startMu.Unlock()
	if h.started {
		return nil, nil
	}
	// The proxies come first: the accounts connect through them.
	if err := h.proxies.Load(); err != nil {
		return nil, err
	}
	if err := h.manager.Load(); err != nil {
		return nil, err
	}
	h.addAccounts(h.manager.Accounts()...)
	if len(h.manager.Accounts()) > 0 {
		h.keepProxies()
	}
	pending := 0
	for _, t := range h.imports {
		n, err := h.manager.NewInTData(t)
		if err != nil {
			return nil, err
		}
		pending += n
	}
	var added []*account.Account
	if pending > 0 {
		if err := offer(ctx); err != nil {
			return nil, err
		}
		for _, t := range h.imports {
			accounts, err := h.manager.ImportTData(ctx, t)
			added = append(added, accounts...)
			if err != nil {
				h.addAccounts(added...)
				return nil, fmt.Errorf("import tdata: %w", err)
			}
		}
		h.addAccounts(added...)
	}
	h.imports, h.started = nil, true
	return added, nil
}

// keepProxies saves the proxies from now on: with an account, the client is
// there to stay, and they are what it connects through. Before that they are
// in memory alone.
func (h *accountWindows) keepProxies() {
	if err := h.proxies.Persist(); err != nil {
		log.Printf("proxies: %v", err)
	}
}

// addAccounts lists accounts the manager has, with their cards.
func (h *accountWindows) addAccounts(accounts ...*account.Account) {
	h.mu.Lock()
	for _, a := range accounts {
		if h.accounts[a.ID] == nil {
			h.accounts[a.ID] = a
			h.order = append(h.order, a.ID)
			h.cardsLoaded = false
		}
	}
	h.mu.Unlock()
	h.loadCards()
	h.notify()
}

// loadCards reads the cards of the listed accounts not read yet.
func (h *accountWindows) loadCards() {
	if h.manager == nil {
		return
	}
	h.mu.Lock()
	loaded := h.cardsLoaded
	h.mu.Unlock()
	if loaded {
		return
	}
	cards, err := h.manager.Cards()
	if err != nil {
		// Without cards the accounts are still usable, only unnamed.
		log.Printf("account list: %v", err)
		return
	}
	photos := make(map[string]image.Image, len(cards))
	for id, card := range cards {
		photos[id] = decodePhoto(id, card.Photo)
	}
	h.mu.Lock()
	for _, id := range h.order {
		if _, ok := h.cards[id]; !ok {
			h.cards[id], h.photos[id] = cards[id], photos[id]
		}
	}
	h.cardsLoaded = true
	h.mu.Unlock()
	h.notify()
}

func decodePhoto(id string, data []byte) image.Image {
	if len(data) == 0 {
		return nil
	}
	im, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		log.Printf("account %s: avatar: %v", id, err)
		return nil
	}
	return im
}

func (h *accountWindows) All() []model.AccountInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	result := make([]model.AccountInfo, 0, len(h.order))
	for i, id := range h.order {
		if h.leaving[id] {
			continue
		}
		result = append(result, model.AccountInfo{
			ID: id, UserID: h.accounts[id].UserID,
			Name: h.nameLocked(id, i+1), Username: h.cards[id].Username, Phone: h.cards[id].Phone,
			Premium: h.cards[id].Premium,
			Avatar:  h.photos[id],
			Open:    h.windows[id] != nil || h.opening[id],
		})
	}
	return result
}

// nameLocked is what account id, the index-th, is called. h.mu must be held.
func (h *accountWindows) nameLocked(id string, index int) string {
	if name := h.cards[id].Name(); name != "" {
		return name
	}
	return fmt.Sprintf("%s %d", h.catalog().T("settings.account"), index)
}

// Add implements model.Accounts: open a sign-in window, or raise the one
// already open.
func (h *accountWindows) Add() {
	h.mu.Lock()
	if window := h.signIn; window != nil {
		h.mu.Unlock()
		// Asked from another window's goroutine: see PerformLater.
		window.PerformLater(system.ActionRaise)
		return
	}
	if h.signInOpening {
		h.mu.Unlock()
		return
	}
	h.signInOpening = true
	h.mu.Unlock()
	h.show(h.windowSpec(nil, nil, false))
}

// show opens the window of spec, or has it take its turn in the one there
// is.
func (h *accountWindows) show(spec appwindow.Spec) {
	h.mu.Lock()
	window := h.window
	h.mu.Unlock()
	if window != nil {
		h.replace(window, spec)
		return
	}
	h.process.Open(spec)
}

// signInLeaver returns what goes from a sign-in back to the account it took
// the window of; nil where the sign-in has a window of its own, or there is
// no account to go back to.
func (h *accountWindows) signInLeaver() func() {
	if !h.takeTurns || h.accountToShow() == "" {
		return nil
	}
	return func() {
		if id := h.accountToShow(); id != "" {
			h.Open(id)
		}
	}
}

// accountToShow is the account used last, or the first if that one is gone
// or being logged out of; "" when there is none.
func (h *accountWindows) accountToShow() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id := h.trayAccountLocked(); !h.leaving[id] {
		return id
	}
	for _, id := range h.order {
		if !h.leaving[id] {
			return id
		}
	}
	return ""
}

// Open implements model.Accounts: focus an existing account window or create
// a new one if it was closed.
func (h *accountWindows) Open(id string) {
	h.mu.Lock()
	if window := h.windows[id]; window != nil {
		h.mu.Unlock()
		h.remember(id)
		window.PerformLater(system.ActionRaise)
		return
	}
	a := h.accounts[id]
	if a == nil || h.opening[id] || h.leaving[id] || h.quitting {
		h.mu.Unlock()
		return
	}
	h.opening[id] = true
	// An account running in the background gets its window back.
	session := h.sessions[id]
	h.mu.Unlock()
	h.remember(id)
	h.notify()
	h.show(h.windowSpec(a, session, false))
}

// trayAccountLocked is the account the tray brings back: the one used last,
// or the first if it is gone; "" when there is none.
func (h *accountWindows) trayAccountLocked() string {
	if id := h.preferences.Global().LastAccountID; h.accounts[id] != nil {
		return id
	}
	if len(h.order) != 0 {
		return h.order[0]
	}
	return ""
}

// ShowAll brings the application back from the tray: it raises the window of
// the account used last, with the XDG activation token if there is one, or
// opens it if the account runs in the background. The windows of the other
// accounts stay as they are.
func (h *accountWindows) ShowAll(token string) {
	h.mu.Lock()
	if h.quitting {
		h.mu.Unlock()
		return
	}
	id := h.trayAccountLocked()
	if id == "" {
		// No account: only the sign-in window can be there.
		window := h.signIn
		h.mu.Unlock()
		if window != nil {
			window.Activate(token)
		}
		return
	}
	if window := h.windows[id]; window != nil {
		h.mu.Unlock()
		window.Activate(token)
		return
	}
	if h.opening[id] || h.leaving[id] {
		h.mu.Unlock()
		return
	}
	h.opening[id] = true
	a, session := h.accounts[id], h.sessions[id]
	h.mu.Unlock()
	h.show(h.windowSpec(a, session, false))
	h.notify()
}

// Quit closes every window and stops every account, and with them the
// process.
func (h *accountWindows) Quit() {
	h.mu.Lock()
	if h.quitting {
		h.mu.Unlock()
		return
	}
	h.quitting = true
	background := map[string]*accountSession{}
	for id, s := range h.sessions {
		if s.window.Load() == nil {
			background[id] = s
		}
	}
	h.mu.Unlock()
	if h.process != nil {
		h.process.CloseAll()
	}
	for id, s := range background {
		go func() {
			defer crash.Recover("stop session", nil)
			s.stop()
			h.forgetSession(id, s)
		}()
	}
}

// lockHidden locks the windows, all out of sight at once, if the settings ask
// for it, and reports whether one is locked.
func (h *accountWindows) lockHidden() (locked bool) {
	h.mu.Lock()
	var apps []*ui.App
	for _, s := range h.sessions {
		if a := s.app.Load(); a != nil {
			apps = append(apps, a)
		}
	}
	h.mu.Unlock()
	for _, a := range apps {
		if a.LockHidden() {
			locked = true
		}
	}
	return locked
}

// keepInBackground reports whether account id keeps running when its window
// closes, or when another account takes its turn there.
func (h *accountWindows) keepInBackground(id string, replaced bool) bool {
	if id == "" {
		return false
	}
	h.mu.Lock()
	keep := !h.quitting && !h.leaving[id]
	h.mu.Unlock()
	return keep && (replaced || h.tray != nil && h.tray.Available())
}

func (h *accountWindows) forgetSession(id string, s *accountSession) {
	h.mu.Lock()
	if h.sessions[id] == s {
		delete(h.sessions, id)
	}
	h.mu.Unlock()
	h.unread.Changed()
}

// hold keeps the process running for background work.
func (h *accountWindows) hold() func() {
	if h.process == nil {
		return func() {}
	}
	return h.process.Hold()
}

func (h *accountWindows) newSession() *accountSession {
	s := newSession(h.hold(), func(s *accountSession) {
		if id := s.accountID(); id != "" {
			h.updateProfile(id, s.store.Me(), s.window.Load())
			h.unread.Changed()
		}
		s.invalidate()
	}, func(s *accountSession) {
		// The music window asks for the main window, to forward a song,
		// save it, or collapse into its bar.
		if id := s.accountID(); id != "" {
			h.Open(id)
		}
	})
	if h.readOnly {
		s.store.SetReadOnly()
	}
	s.store.SetNotices(func(n model.MessageNotice) { h.notice(s, n) })
	return s
}

// LogOut implements model.Accounts. The account's window closes first, so
// that its connection is released; then the session is ended in Telegram,
// as far as Telegram can be reached, and the local data deleted.
func (h *accountWindows) LogOut(id string) {
	h.mu.Lock()
	a := h.accounts[id]
	if a == nil || h.leaving[id] {
		h.mu.Unlock()
		return
	}
	h.leaving[id] = true
	window := h.windows[id]
	session := h.sessions[id]
	var closed chan struct{}
	if window != nil {
		closed = make(chan struct{})
		h.closed[id] = closed
	}
	// The process ends with its last window, so another one has to open
	// first: the next account's, or a sign-in.
	othersOpen := h.signIn != nil || h.signInOpening
	for other, w := range h.windows {
		othersOpen = othersOpen || other != id && w != nil
	}
	next := ""
	for _, other := range h.order {
		if other != id && !h.leaving[other] {
			next = other
			break
		}
	}
	h.mu.Unlock()
	h.notify()
	// Telegram is told even if no window is left open meanwhile.
	release := h.hold()
	if window != nil && !othersOpen {
		if next != "" {
			h.Open(next)
		} else {
			h.Add()
		}
	}
	go func() {
		defer crash.Recover("leave account", func(*crash.Panic) {
			h.mu.Lock()
			delete(h.leaving, id)
			h.mu.Unlock()
			h.notify()
		})
		defer release()
		if window != nil {
			// The window stops the session as it closes, or as what was
			// opened above takes its turn there.
			if !h.takeTurns {
				window.Perform(system.ActionClose)
			}
			<-closed
		} else if session != nil {
			session.stop()
			h.forgetSession(id, session)
		}
		ctx, cancel := context.WithTimeout(context.Background(), logOutTimeout)
		err := h.manager.LogOut(ctx, a)
		cancel()
		if err != nil {
			log.Printf("account %s: log out in Telegram: %v", id, err)
		}
		unlock := h.storageLocks.Lock(a.ID)
		removeErr := h.manager.Remove(a)
		unlock()
		if err := removeErr; err != nil {
			log.Printf("account %s: %v", id, err)
			h.mu.Lock()
			delete(h.leaving, id)
			h.mu.Unlock()
			h.notify()
			return
		}
		if err := storage.LeaveAccount(context.Background(), a.ID); err != nil {
			log.Printf("account %s: remove its browser profiles: %v", id, err)
		}
		h.mu.Lock()
		delete(h.accounts, id)
		h.order = slices.DeleteFunc(h.order, func(other string) bool { return other == id })
		delete(h.cards, id)
		delete(h.photos, id)
		delete(h.leaving, id)
		h.mu.Unlock()
		h.notify()
	}()
}

// InitialAccountID chooses the single account restored at process startup:
// that of the notification clicked to start it, or the one used last.
// Unknown or removed IDs safely fall back to the first saved account.
func (h *accountWindows) InitialAccountID() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id := h.clicked.account; h.accounts[id] != nil {
		return id
	}
	last := h.preferences.Global().LastAccountID
	if h.accounts[last] != nil {
		return last
	}
	if len(h.order) != 0 {
		return h.order[0]
	}
	return ""
}

func (h *accountWindows) remember(id string) {
	if id == "" {
		return
	}
	if err := h.preferences.SetLastAccount(id); err != nil {
		log.Printf("save last account: %v", err)
	}
}

func (h *accountWindows) catalog() localization.Catalog {
	return localization.For(h.preferences.Global().Language)
}

func (h *accountWindows) Subscribe(callback func()) func() {
	h.mu.Lock()
	id := h.nextID
	h.nextID++
	h.subscribers[id] = callback
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.subscribers, id)
		h.mu.Unlock()
	}
}

func (h *accountWindows) notify() {
	h.mu.Lock()
	callbacks := make([]func(), 0, len(h.subscribers))
	for _, callback := range h.subscribers {
		callbacks = append(callbacks, callback)
	}
	h.mu.Unlock()
	for _, callback := range callbacks {
		callback()
	}
}

// startSpec is the first window of the process.
func (h *accountWindows) startSpec() appwindow.Spec {
	return h.windowSpec(nil, nil, true)
}

// windowSpec is the window of account a, attached to its session if it runs
// in the background, or to a new one. Without an account it is a window that
// finds its account on its own: the one the process starts with when startup
// is set, or one signing in to a new account. Either first offers to protect
// local data if an account is about to be added and it is not protected.
func (h *accountWindows) windowSpec(a *account.Account, session *accountSession, startup bool) appwindow.Spec {
	options := h.options
	options.ProfileName = "account-window"
	if a != nil {
		if r := diagnostics.Current(); r != nil {
			options.ProfileName = r.Scope(a.ID)
		}
		h.mu.Lock()
		options.Title = h.catalog().T("app.title") + " — " + h.nameLocked(a.ID, slices.Index(h.order, a.ID)+1)
		h.mu.Unlock()
	}
	if session == nil {
		session = h.newSession()
	}
	var window *appwindow.Window
	var app *ui.App
	return appwindow.Spec{
		Options:   options,
		Activated: func() { h.remember(session.accountID()) },
		Closed: func() {
			session.window.CompareAndSwap(window, nil)
			session.app.CompareAndSwap(app, nil)
			id := session.accountID()
			replaced := window != nil && window.Replaced()
			if !replaced && id != "" && h.security != nil && h.security.Enabled() && h.preferences.Global().LockOnClose {
				session.locked.Store(true)
				// Locked, the account shows nothing of itself: what
				// plays goes on, and its window closes, as the window's
				// own lock does.
				session.music.CloseWindow()
			}
			// No window is active any more, whether the account goes on or not.
			session.store.TellOffline()
			keep := h.keepInBackground(id, replaced)
			stop := func() {
				if !keep {
					session.stop()
					// A sign-in may have got its account meanwhile.
					id = session.accountID()
					h.forgetSession(id, session)
				}
				h.windowClosed(id, window)
			}
			if !replaced || keep {
				stop()
				return
			}
			// What comes next in the window does not wait for Telegram to
			// be let go of; another sign-in may be next.
			if id == "" {
				h.windowClosed(id, window)
			}
			go func() {
				defer crash.Recover("stop session", nil)
				stop()
			}()
		},
		Build: func(w *appwindow.Window) appwindow.Content {
			window = w
			session.window.Store(w)
			if h.takeTurns {
				h.mu.Lock()
				h.window = w
				h.mu.Unlock()
			}
			var leave func()
			if a == nil && !startup {
				leave = h.signInLeaver()
			}
			// The account of a tdata archive the sign-in's corner added,
			// which the sign-in takes in place of the one it signs in.
			imported := make(chan *account.Account, 1)
			content := ui.New(w, session.store, ui.Services{
				Preferences: h.preferences, MiniApps: h.miniapps, Accounts: h, Security: h.security, Proxies: h.proxies,
				PeerBadges:        h.peerBadges,
				Favicons:          h.favicons,
				WindowLocked:      &session.locked,
				CurrentAccount:    session.accountID,
				OpenWindow:        h.process.Open,
				OneWindow:         h.process.Overlay,
				LeaveSignIn:       leave,
				AccountsTakeTurns: h.takeTurns,
				Music:             session.music,
				MediaControls:     h.media,
				OfferEmoji:        true,
				// The points of the account's chats, sent on the user's word.
				OfferRegistrationPoints: true,
				OfferNotifications:      asksToNotify,
				Uninstall:               h.uninstaller(),
				Quit:                    h.Quit,
				ImportTData: func(ctx context.Context, archive []byte) error {
					return h.importTData(ctx, archive, imported)
				},
			})
			app = content
			session.app.Store(content)
			if chat := session.openChat.Swap(0); chat != 0 {
				content.OpenChat(chat)
			}
			if a != nil {
				session.id.Store(a.ID)
				h.bind(a, session, w)
				if chat := h.takeNotice(a.ID); chat != 0 {
					content.OpenChat(chat)
				}
				session.start(func(ctx context.Context) { h.runAccount(ctx, a, session.store) })
				return content
			}
			h.mu.Lock()
			if !startup {
				h.signIn = w
				h.signInOpening = false
			}
			h.mu.Unlock()
			signIn := login.New(w.Invalidate)
			if hasSIM() {
				// The number is at hand, and the device is likely the one
				// that would scan the QR code.
				signIn.StartWithPhone()
			}
			content.RequireLogin(signIn)
			session.start(func(ctx context.Context) {
				if h.security != nil {
					// The window shows the unlock screen meanwhile.
					if err := h.security.WaitUnlocked(ctx); err != nil {
						return
					}
				}
				offered, installOffered := false, false
				offer := func(ctx context.Context) error {
					// The first account is the time to install the program:
					// the installed copy then signs in, in place of this one.
					if !installOffered && h.firstAccount() && install.Offered() {
						installOffered = true
						exe, err := signIn.OfferInstall(ctx)
						if err != nil {
							return err
						}
						if exe != "" {
							h.relaunchAs(exe)
							return context.Canceled
						}
					}
					// In a page's memory the local data are gone with it:
					// there is nothing on a disk to protect.
					if offered || h.security == nil || h.security.Enabled() || !storeKept() {
						return nil
					}
					offered = true
					return signIn.OfferProtection(ctx)
				}
				err := signIn.Run(ctx, func(ctx context.Context, p account.Prompter) error {
					var chosen *account.Account
					if startup {
						added, err := h.start(ctx, offer)
						if err != nil {
							return err
						}
						if len(added) > 0 {
							chosen = added[0]
							h.openOthers(added)
						} else {
							id := h.InitialAccountID()
							h.mu.Lock()
							chosen = h.accounts[id]
							h.mu.Unlock()
						}
					}
					if chosen == nil {
						if err := offer(ctx); err != nil {
							return err
						}
						a, err := h.addOrImported(ctx, p, imported)
						if err != nil {
							return err
						}
						chosen = a
					}
					if err := ctx.Err(); err != nil {
						// The user went back as Telegram let the account
						// in: it is listed, for a window of its own turn.
						return err
					}
					session.id.Store(chosen.ID)
					h.bind(chosen, session, w)
					h.remember(chosen.ID)
					signIn.Finish()
					if chat := h.takeNotice(chosen.ID); chat != 0 {
						content.OpenChat(chat)
					}
					// The sign-in is over: what fails from here on is told
					// by the account's window, not by the sign-in. The
					// account runs on without this worker, which holds the
					// first window.
					session.handOff(func(ctx context.Context) { h.runAccount(ctx, chosen, session.store) })
					return nil
				})
				if err != nil && !errors.Is(err, context.Canceled) {
					log.Print(err)
				}
			})
			return content
		},
	}
}

// importTData adds the accounts of a tdata archive, as -tdata does, and
// hands the first to the sign-in waiting on to: the window it was added
// from. The others are listed, and open windows of their own.
func (h *accountWindows) importTData(ctx context.Context, archive []byte, to chan<- *account.Account) error {
	t, err := account.ReadTData(archive)
	if err != nil {
		return err
	}
	added, err := h.manager.ImportTData(ctx, t)
	if len(added) > 0 {
		h.keepProxies()
		h.addAccounts(added...)
	}
	if err != nil {
		return err
	}
	if len(added) == 0 {
		return ui.ErrNothingImported
	}
	select {
	case to <- added[0]:
	default:
		// The sign-in has one from before that it has not taken yet.
		h.Open(added[0].ID)
	}
	h.openOthers(added)
	return nil
}

// openOthers opens the windows of the accounts added after the first, which
// has one. Where the accounts take turns in one window, they wait in the
// list.
func (h *accountWindows) openOthers(added []*account.Account) {
	if h.takeTurns {
		return
	}
	for _, other := range added[1:] {
		h.Open(other.ID)
	}
}

// addOrImported signs in a new account with p, unless an account of a tdata
// archive comes first on imported: the sign-in under way is then given up,
// and that account is the one.
func (h *accountWindows) addOrImported(ctx context.Context, p account.Prompter, imported <-chan *account.Account) (*account.Account, error) {
	type result struct {
		a   *account.Account
		err error
	}
	signIn, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan result, 1)
	go func() {
		defer crash.Recover("sign-in", func(p *crash.Panic) { done <- result{err: p} })
		a, err := h.manager.Add(signIn, p)
		done <- result{a, err}
	}()
	added := func(r result) (*account.Account, error) {
		if r.err != nil {
			return nil, r.err
		}
		h.keepProxies()
		h.addAccounts(r.a)
		return r.a, nil
	}
	select {
	case r := <-done:
		return added(r)
	case a := <-imported:
		cancel()
		// Add removes what it kept of the sign-in as it returns. One that
		// ended signed in all the same is kept too, listed.
		if r := <-done; r.err == nil {
			added(r)
		}
		return a, nil
	case <-ctx.Done():
		cancel()
		// Let in at the last moment, the account is kept, listed.
		if r := <-done; r.err == nil {
			added(r)
		}
		return nil, ctx.Err()
	}
}

// uninstaller opens the window that uninstalls the program, and quits:
// on Windows a running copy could not be removed. It is nil where the
// program does not install itself, as nobody tried it removing itself
// there.
func (h *accountWindows) uninstaller() func() {
	if !install.Supported() {
		return nil
	}
	return func() {
		exe, err := os.Executable()
		if err == nil {
			err = program.Command(exe, "-uninstall").Start()
		}
		if err != nil {
			log.Printf("open the uninstaller: %v", err)
			return
		}
		h.Quit()
	}
}

// firstAccount reports whether no account was added yet.
func (h *accountWindows) firstAccount() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.order) == 0
}

// relaunchAs ends the process for the installed program exe, which starts
// when it has ended: two copies would share one configuration.
func (h *accountWindows) relaunchAs(exe string) {
	h.mu.Lock()
	h.relaunch = exe
	h.mu.Unlock()
	h.Quit()
}

// relaunched is the program to start as this process ends, or "".
func (h *accountWindows) relaunched() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.relaunch
}

// bind makes w the window of a, and session its session.
func (h *accountWindows) bind(a *account.Account, session *accountSession, w *appwindow.Window) {
	h.mu.Lock()
	h.sessions[a.ID] = session
	h.windows[a.ID] = w
	delete(h.opening, a.ID)
	// A sign-in window that has its account is that account's window now;
	// another Add opens a sign-in of its own.
	if h.signIn == w {
		h.signIn = nil
	}
	title := h.catalog().T("app.title") + " — " + h.nameLocked(a.ID, slices.Index(h.order, a.ID)+1)
	h.mu.Unlock()
	w.SetTitle(title)
	h.notify()
	persistStore()
}

// windowClosed forgets window w, of account id if it had one.
func (h *accountWindows) windowClosed(id string, w *appwindow.Window) {
	h.mu.Lock()
	var closed chan struct{}
	if id != "" && h.windows[id] == w {
		delete(h.windows, id)
		delete(h.opening, id)
		closed = h.closed[id]
		delete(h.closed, id)
	}
	if h.signIn == w {
		h.signIn = nil
	}
	if h.window == w && !w.Replaced() {
		h.window = nil
	}
	h.mu.Unlock()
	if closed != nil {
		close(closed)
	}
	h.notify()
}

// updateProfile records the profile a connected store has loaded, and saves
// it in the account's card if it changed. w is the account's window, nil
// while it runs in the background.
func (h *accountWindows) updateProfile(id string, profile model.Profile, w *appwindow.Window) {
	if profile.Name() == "" {
		return
	}
	if w != nil {
		h.mu.Lock()
		locked := h.sessions[id] != nil && h.sessions[id].locked.Load()
		h.mu.Unlock()
		if !locked {
			w.SetTitle(h.catalog().T("app.title") + " — " + profile.Name())
		}
	}
	old, ok := h.card(id)
	if !ok {
		return
	}
	card := old
	card.FirstName, card.LastName = profile.FirstName, profile.LastName
	card.Username, card.Phone, card.Premium = profile.Username, profile.Phone, profile.Premium
	if card.FirstName == old.FirstName && card.LastName == old.LastName &&
		card.Username == old.Username && card.Phone == old.Phone && card.Premium == old.Premium {
		return
	}
	h.saveCard(id, card, nil)
}

// card returns the card of account id. It reports false when the cards have
// not been read, so that a caller does not replace a saved card it has not
// seen.
func (h *accountWindows) card(id string) (account.Card, bool) {
	h.loadCards()
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cards[id], h.cardsLoaded
}

// saveCard makes card the one of account id, with photo decoded from it or
// nil to keep the current one.
func (h *accountWindows) saveCard(id string, card account.Card, photo image.Image) {
	h.mu.Lock()
	a := h.accounts[id]
	h.cards[id] = card
	if photo != nil || card.PhotoID == 0 {
		h.photos[id] = photo
	}
	h.mu.Unlock()
	if a != nil && h.manager != nil {
		if err := h.manager.SaveCard(a, card); err != nil {
			log.Printf("account %s: save card: %v", id, err)
		}
	}
	h.notify()
}

// refreshPhoto downloads the account's small profile photo into its card
// when it differs from the one saved.
func (h *accountWindows) refreshPhoto(ctx context.Context, a *account.Account, store *tgstore.Store) {
	saved, ok := h.card(a.ID)
	if !ok || store.SelfPhotoID() == saved.PhotoID {
		return
	}
	photoID, data, err := store.SelfPhoto(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("account %s: profile photo: %v", a.ID, err)
		}
		return
	}
	if len(data) > account.MaxCardPhoto {
		log.Printf("account %s: profile photo of %d bytes is too large", a.ID, len(data))
		return
	}
	photo := decodePhoto(a.ID, data)
	if photo == nil {
		photoID, data = 0, nil
	}
	card, _ := h.card(a.ID)
	card.PhotoID, card.Photo = photoID, data
	h.saveCard(a.ID, card, photo)
}

var _ model.Accounts = (*accountWindows)(nil)

// runAccount keeps account a connected until ctx ends. A connection that
// stops is told by the account's window, which offers to make it again,
// unless Telegram ended the session: that has a dialog of its own.
func (h *accountWindows) runAccount(ctx context.Context, a *account.Account, store *tgstore.Store) {
	defer store.UseSecretInbox(nil)
	keepConnected(ctx, func(ctx context.Context) error {
		err := h.runStore(ctx, a, store)
		if err != nil && ctx.Err() == nil && !errors.Is(err, tgstore.ErrSimConfirmed) {
			log.Printf("account %s: %v", a.ID, err)
		}
		return err
	}, store, h.manager)
}

// connection is where keepConnected tells a failure and waits to be asked
// for the connection again.
type connection interface {
	FailConnection(error)
	Reconnects() <-chan struct{}
}

// proxyWatch tells when the proxy the connections are made through changes.
type proxyWatch interface {
	ProxyChanged() <-chan struct{}
}

// keepConnected calls connect until ctx ends or Telegram ends the session;
// after any other failure it waits to be asked for the connection again.
// A change of the proxy, which watch tells of unless it is nil, makes the
// connection again at once, whether it is running or was told as failed:
// what it was ended for is what the user has just changed. So does the SIM
// card of a paused account being confirmed.
func keepConnected(ctx context.Context, connect func(context.Context) error, c connection, watch proxyWatch) {
	changed := func() <-chan struct{} {
		if watch == nil {
			return nil
		}
		return watch.ProxyChanged()
	}
	for {
		attempt, cancel := context.WithCancel(ctx)
		var proxyChanged atomic.Bool
		go func(changed <-chan struct{}) {
			select {
			case <-changed:
				proxyChanged.Store(true)
				cancel()
			case <-attempt.Done():
			}
		}(changed())
		err := connect(attempt)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if proxyChanged.Load() || errors.Is(err, tgstore.ErrSimConfirmed) {
			continue
		}
		if err == nil || tgstore.SessionEnd(err) != model.SessionAlive {
			return
		}
		c.FailConnection(err)
		select {
		case <-c.Reconnects():
		case <-changed():
			// The failure told is not the connection's any more.
			if r, ok := c.(interface{ Reconnect() }); ok {
				r.Reconnect()
				select {
				case <-c.Reconnects():
				default:
				}
			}
		case <-ctx.Done():
			return
		}
	}
}

func (h *accountWindows) runStore(ctx context.Context, a *account.Account, store *tgstore.Store) error {
	if card, ok := h.card(a.ID); ok {
		store.Remember(model.Profile{ID: a.UserID, FirstName: card.FirstName, LastName: card.LastName,
			Username: card.Username, Phone: card.Phone, Badges: model.Badges{Premium: card.Premium}, DC: a.DC})
	}
	var err error
	defer func() { store.Secrets.Stop(errors.Join(err, context.Canceled)) }()
	for {
		err = h.runClient(ctx, a, store)
		if !errors.Is(err, secretchat.ErrSwitch) || ctx.Err() != nil {
			break
		}
		if err = store.UseSecretInbox(nil); err != nil {
			break
		}
		store.Secrets.Switch(ctx, func(ctx context.Context) error {
			i, err := h.manager.SecretInbox(ctx, a, true)
			if err != nil {
				return err
			}
			return i.Close()
		}, func(ctx context.Context) error {
			return h.manager.RetireSecretInbox(ctx, a)
		})
	}
	if why := tgstore.SessionEnd(err); why != model.SessionAlive {
		// The window asks whether to log out; the account stays until then.
		store.EndSession(why)
	}
	return err
}

func (h *accountWindows) runClient(ctx context.Context, a *account.Account, store *tgstore.Store) error {
	store.SetMediaDir(a.MediaPath())
	store.SetMediaLimit(storage.Policy(h.preferences.Global().MediaRules).Limit)
	keep := h.preferences.VisibilityOf(a.ID).Keep
	store.SetKeep(model.Keep{Deleted: keep.Deleted, Edits: keep.Edits})
	store.SetAutoPolicy(storage.AutoPolicy(h.preferences.Global().AutoDownload))
	unlock := h.storageLocks.Lock(a.ID)
	configureErr := store.Configure(ctx, a.ID, a.HistoryPath(), h.security)
	unlock()
	if err := configureErr; err != nil {
		return err
	}
	defer store.Disconnect()
	store.SetLocalPremium(model.LocalPremium(h.preferences.LocalPremiumOf(a.ID)))
	// A missing or locked provisioned inbox must stop the connection
	// before an ordinary getDifference can acknowledge its queue.
	// One opened before stays: two on one database would each write the
	// state of a chat over the other's.
	inbox := store.SecretInbox()
	if inbox == nil {
		var err error
		if inbox, err = h.manager.SecretInbox(ctx, a, false); err != nil {
			return err
		}
	}
	var manager interface {
		telegram.UpdateHandler
		hook.AffectedHandler
	}
	var runUpdates func(context.Context, *telegram.Client) error
	ready := make(chan struct{})
	options := updates.AuthOptions{OnStart: func(context.Context) { close(ready) }}
	if inbox == nil {
		m := store.Updates()
		manager = m
		runUpdates = func(ctx context.Context, client *telegram.Client) error {
			return m.Run(ctx, client.API(), a.UserID, options)
		}
	} else {
		if err := store.UseSecretInbox(inbox); err != nil {
			return err
		}
		m := store.UpdatesWithInbox(inbox)
		manager = m
		runUpdates = func(ctx context.Context, client *telegram.Client) error {
			return m.Run(ctx, client.API(), a.UserID, options)
		}
	}
	watched := store.Watch(manager)
	return h.manager.RunClient(ctx, a, watched, func(ctx context.Context, client *telegram.Client) error {
		store.Attach(client)
		return store.RunUnpaused(ctx, client.API(), func(ctx context.Context) error {
			group, runCtx := errgroup.WithContext(ctx)
			group.Go(func() error {
				return runUpdates(runCtx, client)
			})
			if !h.readOnly {
				group.Go(func() (err error) {
					defer crash.Recover("secret chat exchanges", func(p *crash.Panic) { err = p })
					select {
					case <-runCtx.Done():
						return runCtx.Err()
					case <-ready:
						return store.RunSecrets(runCtx, client.API(), inbox)
					}
				})
			}
			group.Go(func() error {
				if err := store.Load(runCtx, client.API()); err != nil {
					return err
				}
				h.refreshPhoto(runCtx, a, store)
				<-runCtx.Done()
				return nil
			})
			return group.Wait()
		})
	},
		// Updates that come as replies to requests, and the pts of their
		// messages.affected* replies, go to the manager too: without them
		// its pts falls behind after each read, deletion or message sent,
		// and the next update waits for a getDifference.
		store.Middleware(), hook.UpdateHook(watched.Handle), hook.AffectedHook(manager))
}

// Storage takes the account list under the host lock, then releases it
// before asking any store or filesystem for data.
func (h *accountWindows) Storage(ctx context.Context, current string) model.StorageSnapshot {
	return h.storage.Scan(ctx, h.storageSources(), h.security)
}
func (h *accountWindows) PlanCleanup(ctx context.Context, req model.CleanupRequest) model.CleanupPlan {
	return storage.PlanCleanup(ctx, req, h.security, &h.storageLocks, h.storageSources)
}

// PlanMessages implements model.MessagesCleaner.
func (h *accountWindows) PlanMessages(ctx context.Context, req model.MessagesRequest) model.MessagesPlan {
	return storage.PlanMessages(ctx, req, time.Now(), h.security, &h.storageLocks, h.storageSources)
}

// SetStorageException implements model.StorageKeeper.
func (h *accountWindows) SetStorageException(ctx context.Context, account string, chat int64, keep *model.KeepMedia) error {
	return storage.SetException(ctx, account, chat, keep, h.security, &h.storageLocks, h.storageSources)
}

// ApplyStoragePolicy implements model.StorageKeeper: the settings changed.
func (h *accountWindows) ApplyStoragePolicy(ctx context.Context) { h.sweep(ctx, true) }

// followAutoDownload has the accounts running download on their own what the
// settings say, as they change.
func (h *accountWindows) followAutoDownload() {
	h.preferences.Subscribe(func() {
		policy := storage.AutoPolicy(h.preferences.Global().AutoDownload)
		h.mu.Lock()
		stores := make([]*tgstore.Store, 0, len(h.sessions))
		for _, s := range h.sessions {
			stores = append(stores, s.store)
		}
		h.mu.Unlock()
		for _, store := range stores {
			store.SetAutoPolicy(policy)
		}
	})
}

func (h *accountWindows) sweep(ctx context.Context, all bool) {
	policy := storage.Policy(h.preferences.Global().MediaRules)
	h.sweeper.Sweep(ctx, all, time.Now(), policy, h.security, &h.storageLocks, h.storageSources)
}

// keepStorage removes what the settings say is not to be kept of the media of
// the accounts, for as long as the process runs: not at once, while it starts,
// and then as often as the sweeper finds an account due, one unlocked
// meanwhile too.
func (h *accountWindows) keepStorage() {
	defer crash.Recover("remove media not used for long", nil)
	for {
		time.Sleep(2 * time.Minute)
		h.sweep(context.Background(), false)
	}
}

func (h *accountWindows) storageSources() []storage.Source {
	h.mu.Lock()
	var sources []storage.Source
	var sessions []*accountSession
	for i, id := range h.order {
		a := h.accounts[id]
		if a == nil || h.leaving[id] {
			continue
		}
		sources = append(sources, storage.Source{ID: id, Name: h.nameLocked(id, i+1), History: a.HistoryPath(), Media: a.MediaPath()})
		sessions = append(sessions, h.sessions[id])
	}
	h.mu.Unlock()
	locked := false
	if h.security != nil {
		state := h.security.State()
		locked = state.Enabled && !state.Unlocked
	}
	for i, s := range sessions {
		sources[i].Locked = locked
		if s != nil {
			sources[i].Locked = locked || s.locked.Load()
			sources[i].Cache = s.store.Cache()
			sources[i].Activity = s.store.MediaActivity()
			sources[i].Invalidate = s.invalidate
			sources[i].MessagesCleared = s.store.MessagesCleared
		}
	}
	return sources
}

func (h *accountWindows) ClearProfile(ctx context.Context, sh model.StorageShare) model.CleanupResult {
	return storage.ClearProfile(ctx, sh, h.storageSources())
}

func (h *accountWindows) StorageDetails(ctx context.Context, keys []model.StorageKey) map[model.StorageKey]model.StorageDetail {
	return storage.Details(ctx, keys, h.security, &h.storageLocks, h.storageSources)
}
