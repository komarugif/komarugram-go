// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/widget"

	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// pageWidgets are a chat page's widgets alive and the presses over them.
type pageWidgets struct {
	// views are the widgets of the messages laid out, by message: a row is
	// made anew when it comes back on screen, its widget is not. frame
	// numbers the page's frames, for those not laid out in one to be off
	// screen.
	views map[model.MessageKey]*widgetView
	frame int
	// pressed is the press over a widget in this frame, for the menu to
	// wait for the widget's claim of it; menu is the menu waiting.
	pressed widgetPress
	menu    widgetMenuWait
	// selected is the widget pressed last with the mouse, whose selection
	// the copy command copies.
	selected *widgetLive
	// clock is the widgets' clock, nil for the system's: the tests'.
	clock widget.Clock
}

// widgetPress is a press over a widget, as its own area took it.
type widgetPress struct {
	at     time.Duration
	live   *widgetLive
	serial int
}

// widgetMenuWait is a press over a widget the message menu waits on: a
// right click until the widget's claim comes (or widgetClaimWait), a
// finger until the arbiter tells a hold.
type widgetMenuWait struct {
	live   *widgetLive
	serial int
	pos    f32.Point
	at     time.Duration
	top    int
	touch  bool
	// deadline is on the system's clock: it waits for the widget's driver,
	// not for frames.
	deadline time.Time
}

// widgetClock is the clock of the widgets booted, nil for the system's:
// the tests set theirs.
var widgetClock widget.Clock

// liveOptions are what m's widget is brought alive with.
func (p *chatPage) liveOptions(m *model.Message) liveOptions {
	key := m.Key
	var kept map[string]string
	if m.Widget != nil {
		kept = m.Widget.LocalStorage
	}
	src := p.source
	local := m.Local()
	clock := p.widgets.clock
	if clock == nil {
		clock = widgetClock
	}
	return liveOptions{
		key: widgetStorageKey{store: storeIdentity(src), key: key}, kept: kept, clock: clock, invalidate: p.invalidate,
		persist: func(values map[string]string) {
			if s, ok := src.(model.WidgetStorageStore); ok && !local {
				s.SetWidgetStorage(key, values)
			}
		},
	}
}

// storeIdentity is a store as a key of a map: an account's store is a
// pointer; any other is no one's.
func storeIdentity(src any) any {
	if src == nil || !reflect.TypeOf(src).Comparable() {
		return nil
	}
	return src
}

// widgetInput hands the widget what the pointer did over its area since
// the last frame, in its CSS px, at the top of its layout.
func (p *chatPage) widgetInput(gtx layout.Context, v *widgetView, l *widgetLive) {
	scale := gtx.Metric.PxPerDp
	if scale <= 0 {
		scale = 1
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: v, Kinds: pointer.Press | pointer.Release | pointer.Drag | pointer.Move | pointer.Enter | pointer.Leave | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		in := liveInput{x: float64(e.Position.X / scale), y: float64(e.Position.Y / scale), t: l.now(), pointer: int(e.PointerID),
			mouse: e.Source == pointer.Mouse, mods: widgetMods(e.Modifiers)}
		switch e.Kind {
		case pointer.Press:
			in.kind = livePress
			if in.mouse {
				switch {
				case e.Buttons.Contain(pointer.ButtonSecondary):
					in.button = 2
				case e.Buttons.Contain(pointer.ButtonTertiary):
					in.button = 1
				}
			}
			v.serial++
			in.serial = v.serial
			p.widgets.pressed = widgetPress{at: e.Time, live: l, serial: v.serial}
			if in.mouse && in.button == 0 {
				// The message text selected elsewhere goes, as a click beside it
				// does.
				p.activeText = nil
				if s := p.widgets.selected; s != nil && s != l {
					s.clearSelection()
				}
				p.widgets.selected = l
			}
		case pointer.Drag:
			in.kind = liveMove
		case pointer.Move, pointer.Enter:
			if !in.mouse {
				continue
			}
			in.kind = liveHover
		case pointer.Leave:
			if !in.mouse {
				continue
			}
			in.kind = liveLeave
		case pointer.Release:
			in.kind = liveRelease
		case pointer.Cancel:
			in.kind = liveCancel
		default:
			continue
		}
		l.send(in)
	}
}

// widgetSeen marks the widget as on screen in this frame, runs its frames
// while it waits for them, and acts on what it asks to leave the bubble.
func (p *chatPage) widgetSeen(gtx layout.Context, v *widgetView, l *widgetLive, m *model.Message, cat localization.Catalog) {
	w := &p.widgets
	w.watch(v, m.Key)
	v.seen = w.frame
	l.setShown(true, time.Now())
	if l.wantsFrames() {
		l.frame()
		gtx.Execute(op.InvalidateCmd{})
	}
	for _, a := range l.takeAsks() {
		p.widgetLeaves(gtx, a, cat)
	}
}

// widgetLeaves does what a widget asked to take out of its bubble, a press
// Go delivered having let it: a copy shows its text; a link of Telegram's
// opens as one tapped in a message; another is shown in full and opened
// only when the user confirms it. One dialog at a time: what comes while
// one is shown is dropped (sdk-v1.md §5.2).
func (p *chatPage) widgetLeaves(gtx layout.Context, a liveAsk, l localization.Catalog) {
	switch {
	case a.copying:
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(a.text))})
		p.toast.Show(fmt.Sprintf(l.T("history.widget_copied"), a.text))
	case p.link != "":
	case a.kind == widget.ActionOpenTelegramLink:
		if link, ok := model.ParseTelegramLink(a.url); ok && p.openTelegramLink(link) {
			return
		}
		p.link = a.url
		p.linkModal.Open()
	default:
		p.link = a.url
		p.linkModal.Open()
	}
}

// view is the widget of message key, made for its first row.
func (w *pageWidgets) view(key model.MessageKey) *widgetView {
	if v := w.views[key]; v != nil {
		return v
	}
	v := &widgetView{}
	w.watch(v, key)
	return v
}

// watch has the page follow v, a row's widget: it is told it is off screen
// in the frames it is not laid out in.
func (w *pageWidgets) watch(v *widgetView, key model.MessageKey) {
	if w.views == nil {
		w.views = map[model.MessageKey]*widgetView{}
	}
	w.views[key] = v
}

// beginWidgets starts a frame of the history's widgets: those alive whose
// height changed with the bottom anchored have what is above them moved,
// before the history is laid out, so that their bottom stays where it is
// on screen (sdk-v1.md §2.12, §5.6). above is how many rows come before
// the messages.
func (p *chatPage) beginWidgets(gtx layout.Context, above int) {
	w := &p.widgets
	w.frame++
	for key, v := range w.views {
		l := v.alive()
		if l == nil {
			continue
		}
		s := l.state()
		old := v.shown
		v.frameShot = s
		// Against the height drawn last: the one kept, before the first state.
		if s == nil || old == nil || s == old || s.anchor != "bottom" || v.size.Y <= 0 || s.spec.width != old.spec.width || !p.list.Position.BeforeEnd {
			continue
		}
		delta := gtx.Dp(unit.Dp(s.height)) - v.size.Y
		if delta == 0 {
			continue
		}
		i := p.messageIndex(key.MessageID)
		if i < 0 || i >= len(p.messages) || p.messages[i].Widget == nil || p.messages[i].Widget.Height > 0 {
			continue
		}
		if row := above + i; row >= p.list.Position.First && p.heights != nil {
			// On screen or below it: what is above it moves by the change.
			top := p.heights.Prefix(row) - p.heights.Prefix(p.list.Position.First) - int64(p.list.Position.Offset)
			if top < int64(p.viewHeight) {
				p.list.Position.Offset += delta
			}
		}
	}
}

// messageIndex is the index of message id in the history, -1 when it is
// not loaded.
func (p *chatPage) messageIndex(id model.MessageID) int {
	for i := range p.messages {
		if p.messages[i].Key.MessageID == id {
			return i
		}
	}
	return -1
}

// endWidgets ends a frame of the history's widgets: those not laid out in
// it are off screen, and those let go are forgotten.
func (p *chatPage) endWidgets() {
	w := &p.widgets
	now := time.Now()
	for key, v := range w.views {
		l := v.alive()
		if l == nil {
			v.mu.Lock()
			booting := v.booting != nil
			v.mu.Unlock()
			if !booting && now.Sub(v.seenAt) > widgetWarmFor {
				// Not seen for long: what it showed goes with it.
				delete(w.views, key)
			}
			continue
		}
		if v.seen != w.frame {
			l.setShown(false, now)
		}
	}
	sweepLive(now)
	startLiveSweeper()
}

// closeWidgets lets the page's widgets go.
func (p *chatPage) closeWidgets() {
	for _, v := range p.widgets.views {
		v.gone.Store(true)
		if l := v.alive(); l != nil {
			l.close()
		}
	}
	p.widgets.views = nil
	p.widgets.selected = nil
}

// forgetWidgets forgets the Web Storage of widgets whose messages went: the
// cache drops what it keeps of them with the message.
func (p *chatPage) forgetWidgets(rows []goneRow) {
	for _, r := range rows {
		if r.msg.Widget == nil {
			continue
		}
		forgetStorage(widgetStorageKey{store: storeIdentity(p.source), key: r.msg.Key})
		if v := p.widgets.views[r.msg.Key]; v != nil {
			v.gone.Store(true)
			if l := v.alive(); l != nil {
				l.close()
			}
			delete(p.widgets.views, r.msg.Key)
		}
	}
}

// widgetMenuPress takes a press of the menu's area over a widget: the menu
// waits for what the widget claims of it. False for a press elsewhere.
func (p *chatPage) widgetMenuPress(gtx layout.Context, e pointer.Event, top int) bool {
	w := &p.widgets
	pr := w.pressed
	if pr.live == nil || pr.at != e.Time {
		return false
	}
	wait := widgetMenuWait{live: pr.live, serial: pr.serial, pos: e.Position, at: e.Time, top: top, touch: e.Source != pointer.Mouse}
	if wait.touch {
		// A hold is told by the arbiter after HoldTime; a touch that lifted
		// before never is.
		wait.deadline = time.Now().Add(2 * time.Second)
	} else if e.Buttons == pointer.ButtonSecondary {
		wait.deadline = time.Now().Add(widgetClaimWait)
	} else {
		return true
	}
	w.menu = wait
	return true
}

// widgetMenuWaits opens the message menu for a press over a widget the
// bubble took, or forgets one the widget kept.
func (p *chatPage) widgetMenuWaits(gtx layout.Context) {
	w := &p.widgets
	m := &w.menu
	if m.live == nil {
		return
	}
	v, ok := m.live.verdictFor(m.serial)
	switch {
	case ok:
		if !v.widget && v.action == widget.Menu {
			p.openMenu(gtx, m.pos, m.at, m.top)
		}
		*m = widgetMenuWait{}
	case m.live.isClosed() || time.Now().After(m.deadline):
		if !m.touch {
			// No claim came: the menu is the bubble's.
			p.openMenu(gtx, m.pos, m.at, m.top)
		}
		*m = widgetMenuWait{}
	case !m.touch:
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Until(m.deadline))})
	}
}

// widgetSelection is the text the mouse selected in a widget, for the copy
// command.
func (p *chatPage) widgetSelection() string {
	if l := p.widgets.selected; l != nil && !l.isClosed() {
		return l.selected()
	}
	return ""
}

// pointerCursor is the cursor the widget shows where the mouse is.
func (l *widgetLive) pointerCursor() pointer.Cursor {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cursor
}

// selected is the text the mouse selected in the widget.
func (l *widgetLive) selected() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.selection
}

// clearSelection drops the widget's selection, on the driver's goroutine.
func (l *widgetLive) clearSelection() {
	l.mu.Lock()
	had := l.selection != ""
	l.selection = ""
	l.mu.Unlock()
	if had {
		l.send(liveInput{kind: liveClearSelection})
	}
}

// takeAsks is what the widget asked to take out of the bubble since the
// window took it last.
func (l *widgetLive) takeAsks() []liveAsk {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.asks
	l.asks = nil
	return a
}

// verdictFor is the arbiter's word on press serial, and drops those before
// it; false while there is none.
func (l *widgetLive) verdictFor(serial int) (liveVerdict, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, v := range l.verdicts {
		if v.serial == serial {
			l.verdicts = l.verdicts[i+1:]
			return v, true
		}
	}
	return liveVerdict{}, false
}

// liveSweeper lets go of widgets kept warm too long while no window draws.
var liveSweeper sync.Once

func startLiveSweeper() {
	liveSweeper.Do(func() {
		go func() {
			defer crash.Recover("widgets: the sweeper", nil)
			for range time.Tick(5 * time.Second) {
				sweepLive(time.Now())
			}
		}()
	})
}
