// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"

	"gio-mw/defaults"
	"gio-mw/exp/appearance"
	"gio-mw/token"

	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

const (
	callWindowWidth  unit.Dp = 420
	callWindowHeight unit.Dp = 640
)

// callWindow is the window of the room of a call. It needs nothing of the main
// window, which may close first.
type callWindow struct {
	calls   *Calls
	request *callWindowRequest
	w       *appwindow.Window
	// room is of place, made anew as the window comes to show another call.
	room   *callRoom
	l      localization.Catalog
	source model.ConversationStore
	prefs  *preferences.Store

	avatars                 *avatarImages
	images                  imageOps
	mode                    func() themeMode
	theme                   *token.Theme
	fonts                   uint64
	dark, suspended, closed bool
	stopMotion, unsubscribe func()
}

// configureCalls wires the window's pages to the calls of the client.
func (a *App) configureCalls(services Services) {
	if a.calls = services.Calls; a.calls == nil {
		a.calls = NewCalls()
	}
	a.callStore, _ = a.store.(model.GroupCalls)
	a.oneWindow = services.OneWindow
	if a.callStore != nil {
		a.chats.callMark = a.callStore.CallMark
	}
	for _, p := range a.chatPages() {
		a.wireCalls(p)
	}
	a.calls.attach(a)
}

func (a *App) wireCalls(p *chatPage) {
	p.calls, p.groupCalls = a.calls, a.callStore
	p.openCall, p.showCall, p.leaveCall = a.openCall, a.showCall, a.leaveCall
}

// openCall opens the room of chat's call, and has it enter the call for join.
// One the account is in already is left first, once they agree.
func (a *App) openCall(chat model.Chat, join bool) {
	if a.callStore == nil {
		return
	}
	open := func() {
		p := a.calls.show(a.callStore, chat)
		p.join.Store(join)
		a.showCall(p)
	}
	at := a.calls.going()
	if at == nil || at.store == a.callStore && at.chat.ID == chat.ID {
		open()
		return
	}
	l := a.catalog()
	key := "group_call.other"
	if at.chat.Kind == model.KindChannel {
		key = "group_call.other_stream"
	}
	channel := chat.Kind == model.KindChannel
	a.callAsk.open(callAsk{title: l.T(callKey("group_call.title", channel)), text: l.T(callKey(key, channel)), action: l.T("group_call.leave_enter"), do: func(bool) {
		a.calls.leave(at)
		join = true
		open()
	}})
}

// leaveCall leaves the call of at, asked for in the main window's strip: at
// once, or after a question where it can be ended for all.
func (a *App) leaveCall(at *callPlace) {
	if c := at.store.GroupCall(at.chat.ID); c != nil && c.CanManage {
		a.askLeaveCall(at)
		return
	}
	a.calls.leave(at)
}

// askLeaveCall asks over the main window whether to leave the call of at.
func (a *App) askLeaveCall(at *callPlace) {
	c := at.store.GroupCall(at.chat.ID)
	if c == nil || !at.presence().In() {
		return
	}
	a.callAsk.open(callLeaveAsk(c, a.catalog(), func(end bool) {
		if !end {
			a.calls.leave(at)
			return
		}
		a.callJobs.run("end a call", func(ctx context.Context) error { return at.store.EndCall(ctx, at.chat.ID) }, func(l localization.Catalog, err error) {
			if err != nil {
				a.toast.Show(callErrorText(l, c.Channel, err))
			}
		})
	}))
}

// showCall shows the room of p: its window, raised when it is open already, or
// a page over this one.
func (a *App) showCall(p *callPlace) {
	if a.openWindow == nil || a.oneWindow {
		if a.callPage.room == nil || a.callPage.room.place != p {
			room := newCallRoom(a.calls, p, a.layoutAvatar, a.window.Invalidate)
			hide := func() {
				a.callPage.room = nil
				a.calls.hidden(p)
				a.window.Invalidate()
			}
			room.back, room.close = hide, hide
			a.callPage.room = room
		}
		a.calls.shown(p)
		a.window.Invalidate()
		return
	}
	a.calls.shown(p)
	a.openCallWindow()
}

// shown tells that p's room is shown.
func (c *Calls) shown(p *callPlace) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p.shown = true
}

// openCallWindow opens the window of the room, or raises it.
func (a *App) openCallWindow() {
	calls, r := a.calls, new(callWindowRequest)
	calls.mu.Lock()
	open := calls.window
	if open == nil {
		calls.window = r
	}
	calls.mu.Unlock()
	if open != nil {
		if w := open.window.Load(); w != nil {
			w.PerformLater(system.ActionRaise)
			w.Invalidate()
		}
		return
	}
	l, prefs, source := a.catalog(), a.preferences, a.history.source
	mode := func() themeMode { return themeMode(prefs.Global().Theme) }
	opts := appwindow.Options{Title: l.T("group_call.title"), Width: callWindowWidth, Height: callWindowHeight, Locale: a.Locale()}
	a.openWindow(appwindow.Spec{Options: opts, Build: func(w *appwindow.Window) appwindow.Content {
		p := &callWindow{calls: calls, request: r, w: w, l: l, source: source, prefs: prefs, mode: mode}
		p.stopMotion = watchAuxiliaryMotion(w, prefs)
		p.unsubscribe = prefs.Subscribe(w.Invalidate)
		r.window.Store(w)
		if r.kept.Load() {
			w.PerformLater(system.ActionClose)
		}
		return p
	}})
}

func (p *callWindow) Locale() system.Locale { return WindowLocale(p.l) }

func (p *callWindow) Theme(gtx layout.Context) *token.Theme {
	mode := p.mode()
	dark := mode == themeDark || mode == themeAuto && p.w.Appearance.Scheme() == appearance.Dark
	if fonts := defaults.FontsVersion(); p.theme == nil || fonts != p.fonts || dark != p.dark {
		p.fonts, p.dark = fonts, dark
		p.theme = defaults.NewTheme(gtx, appColors{}.scheme(dark))
	}
	p.w.SetFrameDark(dark)
	p.w.SetFrameColor(p.theme.Scheme.Surface.Color.AsNRGBA())
	return p.theme
}

// Update has the room be of the call the client's calls are at: another may
// have been opened since.
func (p *callWindow) Update(layout.Context) {
	at := p.calls.place()
	if at == nil {
		p.close()
		return
	}
	if p.room != nil && p.room.place == at {
		return
	}
	if p.avatars == nil {
		p.avatars = newAvatarImages(p.source, p.w.Invalidate)
	}
	p.room = newCallRoom(p.calls, at, p.drawAvatar, p.w.Invalidate)
	p.room.close = p.close
	p.w.SetTitle(p.l.ChatTitle(at.chat))
}

// close closes the window with nothing more asked.
func (p *callWindow) close() {
	if !p.closed {
		p.closed = true
		p.request.kept.Store(true)
		p.w.PerformLater(system.ActionClose)
	}
}

func (p *callWindow) drawAvatar(gtx layout.Context, id int64, kind model.ChatKind, title string, size unit.Dp) layout.Dimensions {
	if p.avatars == nil {
		return avatar(gtx, id, kind, title, size)
	}
	return p.avatars.layout(gtx, &p.images, false, id, kind, title, size)
}

func (p *callWindow) Layout(gtx layout.Context) {
	if p.suspended || p.room == nil {
		return
	}
	p.images.BeginFrame()
	defer p.images.EndFrame()
	p.room.layout(gtx, p.l)
}

// RecoverFrame leaves the call whose room panicked, and draws the room anew.
func (p *callWindow) RecoverFrame() bool {
	if !p.room.recoverFrame() {
		return false
	}
	p.room = nil
	return true
}

// SetFocused is told as the window gains or loses the keyboard.
func (p *callWindow) SetFocused(focused bool) {
	if p.room != nil && !focused {
		p.room.talk.lost = true
		p.w.Invalidate()
	}
}

func (p *callWindow) SetSuspended(hidden bool) {
	if p.suspended = hidden; hidden {
		p.images.Release()
		if p.avatars != nil {
			p.avatars.media.Release()
		}
	}
}

// Close follows the window closed. A system asks nothing before it closes one,
// so the call goes on and the main window asks whether to leave it; with no
// main window nothing would be left to leave it with, and it is left.
func (p *callWindow) Close() {
	c := p.calls
	c.mu.Lock()
	if c.window == p.request {
		c.window = nil
	}
	c.mu.Unlock()
	at := c.place()
	if at != nil && !p.request.kept.Load() && at.presence().In() {
		if a := c.owner(at, true); a != nil {
			c.ask(a, func(a *App) { a.askLeaveCall(at) })
		} else {
			c.leave(at)
		}
	}
	c.hidden(at)
	p.stopMotion()
	p.unsubscribe()
	if p.avatars != nil {
		p.avatars.media.Close()
	}
	p.images.Release()
}

// lockCalls hides the room as the window locks: the call goes on, unspoken in.
func (a *App) lockCalls() {
	a.callPage.room = nil
	a.callAsk.modal.Close()
	if a.calls != nil && a.callStore != nil {
		a.calls.Lock(a.callStore)
	}
}

// closeCalls lets go of the room as the window closes. One in this window goes
// with it, and so does the call, unless another window is left to tell of it.
func (a *App) closeCalls() {
	if a.calls == nil {
		return
	}
	a.calls.detach(a)
	at := a.calls.place()
	if a.callPage.room != nil {
		a.callPage.room = nil
		a.calls.hidden(at)
	}
	if at != nil && !at.isShown(a.calls) && a.calls.owner(at, true) == nil {
		a.calls.leave(at)
	}
}

// isShown tells whether a room shows p.
func (p *callPlace) isShown(c *Calls) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return p.shown
}

// recoverFrame puts away the page whose layout panicked, and leaves its call.
func (p *callPage) recoverFrame() bool {
	if !p.room.recoverFrame() {
		return false
	}
	p.room.close()
	return true
}
