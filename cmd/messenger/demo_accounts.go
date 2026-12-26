// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"errors"
	"log"
	"slices"
	"strconv"
	"sync"
	"time"

	"gioui.org/io/system"

	"komarugram/internal/appwindow"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/login"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/ui"
)

// demoAccounts are the accounts of the demo: the one it starts with, and
// those the user adds, through the demo's sign-in. They open windows, or
// take turns in one, as the client's do (accountWindows), so that both can
// be tried without an account.
type demoAccounts struct {
	process *appwindow.Host
	options appwindow.Options
	// services are what every window of the demo is given.
	services ui.Services
	// phoneFirst starts a sign-in with the phone number.
	phoneFirst bool
	// opened is called with each window as it opens, and closed with it as
	// it closes for good.
	opened func(a *demoAccount, w *appwindow.Window, content *ui.App)
	closed func(w *appwindow.Window)

	mu     sync.Mutex
	list   []*demoAccount
	added  int
	signIn *appwindow.Window
	// opening is set from Add until its window is built.
	opening     bool
	window      *appwindow.Window
	subscribers map[int]func()
	nextID      int
}

// demoAccount is one account of the demo.
type demoAccount struct {
	id     string
	store  *mockstore.Store
	window *appwindow.Window
}

// demoAccountID is the account the demo starts with.
const demoAccountID = "demo"

var _ model.Accounts = (*demoAccounts)(nil)

func (d *demoAccounts) All() []model.AccountInfo {
	d.mu.Lock()
	defer d.mu.Unlock()
	all := make([]model.AccountInfo, 0, len(d.list))
	for _, a := range d.list {
		me := a.store.Me()
		all = append(all, model.AccountInfo{
			ID: a.id, UserID: me.ID, Name: me.Name(), Username: me.Username, Phone: me.Phone, Premium: me.Premium,
			Open: a.window != nil,
		})
	}
	return all
}

func (d *demoAccounts) find(id string) *demoAccount {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, a := range d.list {
		if a.id == id {
			return a
		}
	}
	return nil
}

// Open implements model.Accounts.
func (d *demoAccounts) Open(id string) {
	a := d.find(id)
	if a == nil {
		return
	}
	d.mu.Lock()
	w := a.window
	d.mu.Unlock()
	if w != nil {
		w.PerformLater(system.ActionRaise)
		return
	}
	d.show(d.spec(a, false))
}

// Add implements model.Accounts: the account is listed once its sign-in is
// done.
func (d *demoAccounts) Add() {
	d.mu.Lock()
	if d.signIn != nil || d.opening {
		w := d.signIn
		d.mu.Unlock()
		if w != nil {
			w.PerformLater(system.ActionRaise)
		}
		return
	}
	d.opening = true
	d.added++
	id := demoAccountID + "-" + strconv.Itoa(d.added)
	d.mu.Unlock()
	a := &demoAccount{id: id, store: mockstore.New(time.Now(), 20)}
	go func() {
		defer crash.Recover("demo account", nil)
		if err := a.store.EditProfile(context.Background(), model.ProfileEdit{FirstName: "Комару", Username: "komaru_demo"}); err != nil {
			log.Printf("demo account: %v", err)
		}
		d.notify()
	}()
	d.show(d.spec(a, true))
}

// LogOut implements model.Accounts. Nothing is kept of an account of the
// demo: with the last one gone, the next is signed in to.
func (d *demoAccounts) LogOut(id string) {
	a := d.find(id)
	if a == nil {
		return
	}
	d.mu.Lock()
	d.list = slices.DeleteFunc(d.list, func(other *demoAccount) bool { return other == a })
	next := ""
	if len(d.list) > 0 {
		next = d.list[0].id
	}
	w := a.window
	d.mu.Unlock()
	if next != "" {
		d.Open(next)
	} else {
		d.Add()
	}
	if w != nil && !oneWindow {
		w.PerformLater(system.ActionClose)
	}
	d.notify()
}

func (d *demoAccounts) Subscribe(f func()) func() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.subscribers == nil {
		d.subscribers = map[int]func(){}
	}
	id := d.nextID
	d.nextID++
	d.subscribers[id] = f
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		delete(d.subscribers, id)
	}
}

func (d *demoAccounts) notify() {
	d.mu.Lock()
	var fs []func()
	for _, f := range d.subscribers {
		fs = append(fs, f)
	}
	d.mu.Unlock()
	for _, f := range fs {
		f()
	}
}

// show opens the window of spec, or has it take its turn in the one window.
func (d *demoAccounts) show(spec appwindow.Spec) {
	d.mu.Lock()
	w := d.window
	d.mu.Unlock()
	// -demo-panic is of the first window.
	spec.Options.DemoPanic = false
	if oneWindow && w != nil {
		d.process.Replace(w, spec)
		return
	}
	d.process.Open(spec)
}

// leaver goes back from a sign-in to the first account, where the sign-in
// took its window.
func (d *demoAccounts) leaver() func() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !oneWindow || len(d.list) == 0 {
		return nil
	}
	id := d.list[0].id
	return func() { d.Open(id) }
}

// spec is the window of a, behind the demo's sign-in when signIn is set.
func (d *demoAccounts) spec(a *demoAccount, signIn bool) appwindow.Spec {
	ctx, stop := context.WithCancel(context.Background())
	var window *appwindow.Window
	return appwindow.Spec{
		Options: d.options,
		Closed: func() {
			stop()
			d.mu.Lock()
			if a.window == window {
				a.window = nil
			}
			if d.signIn == window {
				d.signIn = nil
			}
			d.mu.Unlock()
			if window != nil && !window.Replaced() {
				d.closed(window)
			}
			d.notify()
		},
		Build: func(w *appwindow.Window) appwindow.Content {
			window = w
			services := d.services
			services.Accounts, services.AccountID, services.AccountsTakeTurns = d, a.id, oneWindow
			if signIn {
				services.LeaveSignIn = d.leaver()
			}
			content := ui.New(w, a.store, services)
			d.mu.Lock()
			d.window = w
			if signIn {
				d.signIn, d.opening = w, false
			} else {
				a.window = w
			}
			d.mu.Unlock()
			d.opened(a, w, content)
			d.notify()
			if !signIn {
				return content
			}
			l := login.New(w.Invalidate)
			if d.phoneFirst {
				l.StartWithPhone()
			}
			content.RequireDemoLogin(l)
			go func() {
				defer crash.Recover("demo sign-in", nil)
				if err := demoSignIn(ctx, l, a.id == demoAccountID, demoPause); err != nil {
					if !errors.Is(err, context.Canceled) {
						log.Print(err)
					}
					return
				}
				d.mu.Lock()
				if d.signIn == w {
					d.signIn, a.window = nil, w
				}
				d.list = append(d.list, a)
				d.mu.Unlock()
				d.notify()
			}()
			return content
		},
	}
}
