// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/app"
	"gioui.org/gpu/headless"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

const (
	callChatManaged   = 14
	callChatBig       = 7
	callChatStream    = 4
	callChatScheduled = 13
)

func (h *columnHarness) demo() *mockstore.Store { return h.a.store.(*mockstore.Store) }

// room opens the room of chat's call from its bar.
func (h *columnHarness) room(chat int64) *callRoom {
	h.t.Helper()
	h.a.open(chatPick{ID: chat})
	h.frames(3)
	h.a.openCall(h.a.history.chatShown(), false)
	waitFor(h.t, "the room", h.frame, func() bool { return h.a.callPage.room != nil && !h.a.callPage.room.loading })
	return h.a.callPage.room
}

func (h *columnHarness) inCall(chat int64, phase model.CallPhase, microphone model.CallMicrophone) {
	h.demo().ShowPresence(model.CallPresence{Chat: chat, Phase: phase, Microphone: microphone})
	h.frames(3)
}

func TestCallBar(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 820))
	h.a.open(chatPick{ID: callChatManaged})
	h.frames(3)
	if !h.shows("Видеочат") || !h.shows("8 участников") {
		t.Fatal("no bar over a chat with a call")
	}
	if h.a.openCall(h.a.history.chatShown(), false); h.a.callPage.room == nil {
		t.Fatal("no room")
	}
	h.frames(3)
	h.escape()
	h.frames(3)
	if h.a.callPage.shown() || h.a.calls.place() != nil {
		t.Fatal("Escape left the room open, or the call held")
	}
	h.demo().ShowCall(callChatManaged, nil)
	h.frames(3)
	if h.a.history.callBar.shown != nil {
		t.Fatal("the bar of a call that ended stays")
	}
}

// Entering asks once how the account is seen, and leaving, of who may end the
// call, asks too.
func TestCallJoinLeave(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 820))
	r := h.room(callChatManaged)
	h.tap("Войти")
	waitFor(t, "whom to enter as", h.frame, r.as.modal.Shown)
	h.frames(3)
	h.tap("Войти")
	waitFor(t, "the call", h.frame, func() bool { return r.place.presence().Phase == model.CallIn })
	h.frames(3)
	if !h.shows("Включить микрофон") {
		t.Fatal("entered with the microphone on")
	}
	h.tap("Включить микрофон")
	waitFor(t, "the microphone", h.frame, func() bool { return r.place.presence().Microphone == model.MicrophoneOn })
	r.back()
	h.frames(3)
	if h.a.callPage.shown() || h.a.calls.going() == nil || !h.shows("Вас слышат") {
		t.Fatal("the call does not go on in the strip")
	}
	h.tap("Выйти")
	h.frames(3)
	if !h.a.callAsk.modal.Shown() {
		t.Fatal("left without a question")
	}
	h.tap("Выйти")
	waitFor(t, "out", h.frame, func() bool { return h.a.calls.place() == nil })
}

// Of two calls the account is in one: the second asks to leave the first.
func TestCallOther(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 820))
	h.room(callChatManaged)
	h.inCall(callChatManaged, model.CallIn, model.MicrophoneOff)
	h.a.callPage.room.back()
	h.a.open(chatPick{ID: callChatBig})
	h.frames(3)
	h.a.openCall(h.a.history.chatShown(), true)
	h.frames(3)
	if !h.a.callAsk.modal.Shown() || h.a.calls.going().chat.ID != callChatManaged {
		t.Fatal("the first call was left unasked")
	}
	h.tap("Выйти и войти")
	h.frames(3)
	if at := h.a.calls.place(); at == nil || at.chat.ID != callChatBig {
		t.Fatal("the second call did not open")
	}
}

func TestCallPushToTalk(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 820))
	r := h.room(callChatManaged)
	h.inCall(callChatManaged, model.CallIn, model.MicrophoneOff)
	microphone := func(want model.CallMicrophone) func() bool {
		return func() bool { return r.place.presence().Microphone == want }
	}
	h.router.Queue(key.Event{Name: key.NameSpace, State: key.Press})
	waitFor(t, "speaking", h.frame, microphone(model.MicrophoneOn))
	h.router.Queue(key.Event{Name: key.NameSpace, State: key.Release})
	h.frames(5)
	if !microphone(model.MicrophoneOn)() {
		t.Fatal("the last word is cut")
	}
	waitFor(t, "silent", h.frame, microphone(model.MicrophoneOff))
	// A window that loses the keyboard hears of no release.
	h.router.Queue(key.Event{Name: key.NameSpace, State: key.Press})
	waitFor(t, "speaking", h.frame, microphone(model.MicrophoneOn))
	h.a.SetFocused(false)
	waitFor(t, "silent", h.frame, microphone(model.MicrophoneOff))
}

// silentCalls are the calls of a client that cannot enter one.
type silentCalls struct{ model.GroupCalls }

func (silentCalls) CallSession() model.CallSession { return nil }

func TestCallUnready(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 820))
	r := h.room(callChatManaged)
	r.place.store = silentCalls{r.place.store}
	h.frames(3)
	if !h.shows(h.a.catalog().T("group_call.join_unready")) {
		t.Fatal("the button is dead, and nothing tells why")
	}
	h.tap("Войти")
	r.place.join.Store(true)
	h.frames(3)
	if r.entering || r.as.modal.Shown() {
		t.Fatal("tries to enter")
	}
}

func TestCallPages(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 820))
	r := h.room(callChatBig)
	if c := r.call(); c.All || len(c.Members) != 20 {
		t.Fatalf("%d members at first", len(c.Members))
	}
	r.list.ScrollTo(18)
	waitFor(t, "the next page", h.frame, func() bool { return len(r.call().Members) > 20 })
}

// A panic in the room leaves the call, and the window draws on.
func TestCallRecovers(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 820))
	r := h.room(callChatManaged)
	draw := r.avatar
	r.avatar = nil
	r.rows = nil // Writing to it panics.
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("no panic")
			}
		}()
		h.frame()
	}()
	r.avatar = draw
	if !h.a.RecoverFrame() || h.a.callPage.shown() {
		t.Fatal("the room stays")
	}
	h.frames(3)
}

func TestCallSuspended(t *testing.T) {
	c := NewCalls()
	if c.going() != nil || c.place() != nil {
		t.Fatal("a call of nobody")
	}
	c.Lock(nil)
	c.Forget(nil)
	(*Calls)(nil).Lock(nil)
}

func TestRenderGroupCall(t *testing.T) {
	dir := os.Getenv("CALL_PNG_DIR")
	if dir == "" {
		t.Skip("set CALL_PNG_DIR")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(assetsRoot)
	for _, k := range []struct {
		name string
		size image.Point
		lang string
	}{{"window", image.Pt(420, 640), "ru"}, {"wide", image.Pt(1000, 720), "ru"}, {"en", image.Pt(420, 640), "en"}} {
		t.Run(k.name, func(t *testing.T) {
			rendering(t, func(t *testing.T) { renderCall(t, dir, k.name, renderSize(k.size, 1), k.lang) })
		})
	}
	t.Run("bars", func(t *testing.T) { rendering(t, func(t *testing.T) { renderCallBars(t, dir) }) })
}

type callShots struct {
	*columnHarness
	dir, prefix string
}

func (h *callShots) save(name string) {
	h.t.Helper()
	h.frames(3)
	win, err := headless.NewWindow(h.size.X, h.size.Y)
	if err != nil {
		h.t.Fatal(err)
	}
	defer win.Release()
	saveInfoFrame(h.t, win, &h.ops, h.size, filepath.Join(h.dir, h.prefix+"-"+name+".png"))
}

func (h *callShots) both(name string) {
	h.save(name)
	h.dark = true
	h.save(name + "-dark")
	h.dark = false
}

func (h *callShots) hover(name string) {
	h.t.Helper()
	at := center(semanticsOf(&h.router).control(h.t, semantic.Button, name).Desc.Bounds)
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at})
	h.frames(60)
}

func (h *callShots) away() {
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: layout.FPt(h.size.Sub(image.Pt(1, 1)))})
	h.frames(20)
}

func renderCall(t *testing.T, dir, prefix string, size image.Point, lang string) {
	h := &callShots{newColumnHarnessLanguage(t, size, lang), dir, prefix}
	l := h.a.catalog()
	r := h.room(callChatManaged)
	// A window of its own has no way back but its cross.
	if prefix != "wide" {
		r.back = nil
	}
	h.both("out")
	able := r.place.store
	r.place.store = silentCalls{able}
	h.both("unready")
	r.place.store = able
	h.inCall(callChatManaged, model.CallIn, model.MicrophoneOff)
	h.both("in")
	if lang != "ru" {
		h.tap("Анна Смирнова")
		h.frames(20)
		h.save("menu")
		return
	}
	for name, p := range map[string]model.CallPresence{
		"live": {Microphone: model.MicrophoneOn}, "silenced": {Microphone: model.MicrophoneSilenced}, "hand": {Microphone: model.MicrophoneHand},
	} {
		h.inCall(callChatManaged, model.CallIn, p.Microphone)
		h.both(name)
	}
	h.inCall(callChatManaged, model.CallJoining, model.MicrophoneOff)
	h.save("connecting")
	h.inCall(callChatManaged, model.CallReturning, model.MicrophoneOff)
	h.save("reconnecting")
	h.inCall(callChatManaged, model.CallIn, model.MicrophoneOff)
	h.hover("Анна Смирнова")
	h.save("row-hover")
	h.hover(l.T("group_call.silenced"))
	h.save("state-hover")
	h.hover(l.T("group_call.unmute"))
	h.save("microphone-hover")
	h.hover(l.T("group_call.leave_title"))
	h.save("leave-hover")
	h.hover(l.T("group_call.more"))
	h.save("more-hover")
	h.away()
	h.tap("Анна Смирнова")
	h.frames(20)
	h.both("menu-admin")
	h.hover(l.T("group_call.remove"))
	h.save("menu-hover")
	h.tap(l.T("group_call.remove"))
	h.frames(20)
	h.away()
	h.both("remove")
	h.escape()
	h.frames(20)
	h.tap(l.T("group_call.more"))
	h.frames(20)
	h.save("menu-room")
	h.tap(l.T("group_call.end"))
	h.frames(20)
	h.save("end")
	h.escape()
	h.frames(20)
	r.leave(r.call(), l)
	h.frames(20)
	h.both("leave")
	h.escape()
	h.frames(20)
	h.inCall(0, model.CallOut, model.MicrophoneOff)

	r.enter()
	waitFor(t, "whom to enter as", h.frame, r.as.modal.Shown)
	h.frames(20)
	h.both("join-as")
	h.escape()
	h.frames(20)

	whole := *r.call()
	for _, n := range []int{0, 1, 2, 5} {
		c := whole
		c.Members, c.Count, c.CanManage = whole.Members[:n], n, false
		h.demo().ShowCall(callChatManaged, &c)
		h.save([]string{"nobody", "one", "two", "", "", "five"}[n])
	}
	h.inCall(callChatManaged, model.CallIn, model.MicrophoneOff)
	h.tap("Анна Смирнова")
	h.frames(20)
	h.save("menu-member")
	h.escape()
	h.frames(20)
	h.inCall(0, model.CallOut, model.MicrophoneOff)
	c := whole
	c.Loaded, c.Members = false, nil
	h.demo().ShowCall(callChatManaged, &c)
	r.loading = true
	h.save("loading")
	r.loading, r.err = false, os.ErrDeadlineExceeded
	h.both("error")
	r.err = nil
	h.demo().ShowCall(callChatManaged, nil)
	h.save("over")
	r.close()

	for name, chat := range map[string]int64{"big": callChatBig, "stream": callChatStream, "scheduled": callChatScheduled} {
		h.room(chat).back = nil
		h.both(name)
		h.a.callPage.room.close()
		h.frames(3)
	}
}

func renderCallBars(t *testing.T, dir string) {
	h := &callShots{newColumnHarness(t, renderSize(image.Pt(1000, 720), 1)), dir, "bar"}
	l := h.a.catalog()
	for _, k := range []struct {
		name string
		chat int64
	}{{"group", callChatManaged}, {"titled", callChatBig}, {"stream", callChatStream}, {"scheduled", callChatScheduled}} {
		h.a.open(chatPick{ID: k.chat})
		h.frames(20)
		h.both(k.name)
	}
	h.hover(l.T("group_call.remind"))
	h.save("button-hover")
	h.away()
	h.a.open(chatPick{ID: callChatManaged})
	h.frames(3)
	h.hover(l.T("group_call.title"))
	h.save("hover")
	h.away()
	c := *h.demo().GroupCall(callChatManaged)
	c.Title = "Очень длинное название видеочата, которое никак не помещается в одну строку полосы над перепиской"
	h.demo().ShowCall(callChatManaged, &c)
	h.save("long")
	c.Members, c.Count, c.Title = nil, 0, ""
	h.demo().ShowCall(callChatManaged, &c)
	h.save("nobody")
	h.room(callChatManaged).back()
	h.inCall(callChatManaged, model.CallIn, model.MicrophoneOff)
	h.a.calls.show(h.a.callStore, h.a.history.chatShown())
	h.inCall(callChatManaged, model.CallIn, model.MicrophoneOff)
	h.frames(30)
	h.both("strip")
	h.hover(l.T("group_call.unmute"))
	h.frames(60)
	h.save("strip-hover")
	h.away()
	h.a.open(chatPick{ID: callChatBig})
	h.frames(30)
	h.save("strip-and-bar")
}

// The room has a window of its own where the client can open one. Its cross
// leaves the call going, and the main window asks; the call that is left closes
// the window with nothing asked.
func TestCallWindow(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 820))
	var opened []*callWindow
	h.a.openWindow = func(s appwindow.Spec) {
		opened = append(opened, s.Build(&appwindow.Window{Window: new(app.Window), Motion: h.a.window.Motion}).(*callWindow))
	}
	var ops op.Ops
	draw := func(w *callWindow) {
		ops.Reset()
		gtx := layout.Context{Ops: &ops, Now: h.now, Constraints: layout.Exact(image.Pt(420, 640)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
		w.Update(gtx)
		w.Layout(gtx)
	}
	h.a.open(chatPick{ID: callChatManaged})
	h.frames(3)
	chat := h.a.history.chatShown()
	h.a.openCall(chat, false)
	h.a.openCall(chat, false)
	if len(opened) != 1 || h.a.callPage.shown() {
		t.Fatalf("%d windows, the page shown: %v", len(opened), h.a.callPage.shown())
	}
	draw(opened[0])
	h.inCall(callChatManaged, model.CallIn, model.MicrophoneOff)
	opened[0].Close()
	h.frames(3)
	if h.a.calls.going() == nil || !h.a.callAsk.modal.Shown() {
		t.Fatal("the cross left the call, or nobody asked")
	}
	h.escape()
	h.frames(20)

	h.a.openCall(chat, false)
	if len(opened) != 2 {
		t.Fatal("the window does not open again")
	}
	draw(opened[1])
	h.a.calls.leave(h.a.calls.place())
	waitFor(t, "out", h.frame, func() bool { return h.a.calls.going() == nil })
	opened[1].room.close()
	opened[1].Close()
	h.frames(3)
	if h.a.callAsk.modal.Shown() || h.a.calls.place() != nil {
		t.Fatal("asks about a call that was left")
	}
}
