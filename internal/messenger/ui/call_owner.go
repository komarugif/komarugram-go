// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/io/system"

	"komarugram/internal/appwindow"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// Calls is the room of a video chat or a live stream, one for all of the
// client: as Music, it outlives the main windows, which tell of the call that
// goes on and open its room. Its methods may be called from any goroutine.
type Calls struct {
	mu sync.Mutex
	// at is the call whose room is open or which the account is in, nil for
	// none.
	at *callPlace
	// window is the room's window, nil while it is closed or a page of the main
	// window shows it.
	window *callWindowRequest
	apps   []*App
	// asked is what the main windows are to do on their next frame.
	asked map[*App][]func(*App)
	// told: the account was told, once in a run, that others see it in a call.
	told atomic.Bool
}

// callPlace is a call: whose and of which account.
type callPlace struct {
	store model.GroupCalls
	chat  model.Chat
	stop  func()
	// join has the room enter the call as it opens.
	join atomic.Bool
	// shown: a room shows the call.
	shown bool
}

type callWindowRequest struct {
	window atomic.Pointer[appwindow.Window]
	// kept says the window is closed for the client's own reasons, which ask
	// nothing about the call.
	kept atomic.Bool
}

// NewCalls is the calls of a client.
func NewCalls() *Calls { return &Calls{asked: map[*App][]func(*App){}} }

func (c *Calls) attach(a *App) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.apps = append(c.apps, a)
}

func (c *Calls) detach(a *App) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.apps = slices.DeleteFunc(c.apps, func(o *App) bool { return o == a })
	delete(c.asked, a)
}

// presence is the account's in p's call; out of it, when it is in none.
func (p *callPlace) presence() model.CallPresence {
	if p == nil {
		return model.CallPresence{}
	}
	s := p.store.CallSession()
	if s == nil {
		return model.CallPresence{}
	}
	if at := s.Presence(); at.Chat == p.chat.ID {
		return at
	}
	return model.CallPresence{}
}

// place is the call that is open or gone into.
func (c *Calls) place() *callPlace {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

// going is the call the account is in, nil for none.
func (c *Calls) going() *callPlace {
	if c == nil {
		return nil
	}
	if p := c.place(); p.presence().In() {
		return p
	}
	return nil
}

// show makes the call of chat the one of the room, and lets the one before
// go: the caller has asked about a call the account was in.
func (c *Calls) show(store model.GroupCalls, chat model.Chat) *callPlace {
	c.mu.Lock()
	p := c.at
	if p != nil && p.store == store && p.chat.ID == chat.ID {
		p.shown = true
		c.mu.Unlock()
		return p
	}
	before := p
	p = &callPlace{store: store, chat: chat, shown: true}
	c.at = p
	c.mu.Unlock()
	c.drop(before)
	stop := store.WatchGroupCall(chat.ID, func() { c.changed(p) })
	c.mu.Lock()
	p.stop = stop
	gone := c.at != p
	c.mu.Unlock()
	if gone {
		c.drop(p)
	}
	c.redraw()
	return p
}

// drop stops watching p's call.
func (c *Calls) drop(p *callPlace) {
	if p == nil {
		return
	}
	c.mu.Lock()
	stop := p.stop
	p.stop = nil
	c.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// hidden tells that p's room is shown no more: a call the account is not in
// is let go with it.
func (c *Calls) hidden(p *callPlace) {
	c.mu.Lock()
	if c.at != p || p == nil {
		c.mu.Unlock()
		return
	}
	p.shown = false
	c.mu.Unlock()
	c.changed(p)
}

// changed follows a change of p's call.
func (c *Calls) changed(p *callPlace) {
	in := p.presence().In()
	c.mu.Lock()
	gone := c.at == p && !p.shown && !in
	if gone {
		c.at = nil
	}
	c.mu.Unlock()
	if gone {
		c.drop(p)
	}
	c.redraw()
}

// redraw draws the room and the main windows, which tell of the call.
func (c *Calls) redraw() {
	c.mu.Lock()
	apps, r := slices.Clone(c.apps), c.window
	c.mu.Unlock()
	for _, a := range apps {
		a.window.Invalidate()
	}
	if r != nil {
		if w := r.window.Load(); w != nil {
			w.Invalidate()
		}
	}
}

// owner is a main window of the account p's call is of, or, with others, of
// another; nil for none.
func (c *Calls) owner(p *callPlace, others bool) *App {
	c.mu.Lock()
	defer c.mu.Unlock()
	var other *App
	for _, a := range c.apps {
		if a.callStore == p.store {
			return a
		}
		other = a
	}
	if others {
		return other
	}
	return nil
}

// ask has the main window a do something on its next frame, and raises it.
func (c *Calls) ask(a *App, do func(*App)) {
	c.mu.Lock()
	c.asked[a] = append(c.asked[a], do)
	c.mu.Unlock()
	a.window.PerformLater(system.ActionRaise)
	a.window.Invalidate()
}

// takeAsked is what a is asked to do, once.
func (c *Calls) takeAsked(a *App) []func(*App) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.asked[a]
	delete(c.asked, a)
	return out
}

// Forget lets go of a call of an account that stops: store is the account's.
func (c *Calls) Forget(store any) {
	if c == nil {
		return
	}
	p := c.place()
	if p == nil || any(p.store) != store {
		return
	}
	c.closeWindow()
	c.leave(p)
	c.hidden(p)
}

// Lock hides the call of an account that locks: its room closes, and nothing
// is said over a locked client, though what others say is still heard.
func (c *Calls) Lock(store any) {
	if c == nil {
		return
	}
	p := c.place()
	if p == nil || any(p.store) != store {
		return
	}
	if p.presence().Microphone == model.MicrophoneOn {
		if err := p.store.CallSession().SetMicrophone(false); err != nil {
			log.Printf("turn off the microphone of a locked account: %v", err)
		}
	}
	c.closeWindow()
	c.hidden(p)
}

// closeWindow closes the room's window with nothing asked.
func (c *Calls) closeWindow() {
	c.mu.Lock()
	r := c.window
	c.window = nil
	c.mu.Unlock()
	if r == nil {
		return
	}
	r.kept.Store(true)
	if w := r.window.Load(); w != nil {
		w.PerformLater(system.ActionClose)
	}
}

// leave leaves p's call, in the background: Telegram is told of it even once
// the room is gone.
func (c *Calls) leave(p *callPlace) {
	if !p.presence().In() {
		return
	}
	session := p.store.CallSession()
	go func() {
		defer c.changed(p)
		defer crash.Recover("leave a call", nil)
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		defer cancel()
		if err := session.LeaveCall(ctx); err != nil {
			log.Printf("leave a call: %v", err)
		}
	}()
}

// callTimeout is how long a request about a call may take.
const callTimeout = 35 * time.Second
