// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/litehtml"
	"komarugram/pkg/widget"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// Widgets alive in the history (step 6 of docs/HTML_WIDGETS.md). A widget
// seen keeps its engine, validator and renderer (widgetLive): it takes the
// pointer, runs its timers, and its frames while it is seen; off screen it is
// told so (no frames, timers at 1 Hz) and kept warm, then let go after
// widgetWarmFor or when the room of another is needed. Seen again, it boots
// anew, its last picture shown until its first state is drawn: only its Web
// Storage is kept, as the SDK has it.
//
// Every call into the widget's modules runs on its own goroutine, the
// driver's: the window hands it input and frames, and takes the display
// lists it painted, never waiting on a module. What leaves the bubble, a
// link or a copy, is decided here: a widget gets one for each press Go
// itself delivered to it and gave it, whatever its renderer says of its
// events.

// The bounds of the widgets alive.
const (
	// maxLiveWidgets is how many widgets are alive at once, seen or warm:
	// each holds 14.3 MB of the sandbox's budget of 256 for its engine and
	// validator, and 3.3 MB for its renderer.
	maxLiveWidgets = 8
	// widgetWarmFor is how long a widget off screen is kept alive.
	widgetWarmFor = 30 * time.Second
	// widgetTapFor is how long a press delivered lets the widget open a
	// link or copy: what its handler does in that press's task.
	widgetTapFor = 5 * time.Second
	// widgetClaimWait is how long a right click over a widget waits for the
	// widget's claim before the menu opens anyway (sdk-v1.md §5.5).
	widgetClaimWait = 150 * time.Millisecond
	// widgetHeightEvery is how often the height of a widget alive is told
	// the store: it may change every frame.
	widgetHeightEvery = 2 * time.Second
	// widgetStorageDelay is how long a commit of localStorage waits to be
	// written, at once when the widget is let go (sdk-v1.md §5.4).
	widgetStorageDelay = time.Second
	// maxWidgetCrashes stops booting a widget after it stopped so many
	// times in a row in this process (D22).
	maxWidgetCrashes = 2
)

// liveInputKind is what the window hands a widget.
type liveInputKind uint8

const (
	livePress liveInputKind = iota
	liveMove
	liveRelease
	liveCancel
	liveHover
	liveLeave
	liveHold
	liveClearSelection
)

// liveInput is a pointer's event over a widget, in CSS px of the widget, at
// t ms on the widget's clock.
type liveInput struct {
	kind    liveInputKind
	x, y, t float64
	pointer int
	mouse   bool
	button  int
	mods    litehtml.Modifiers
	// serial numbers the presses, for the window to know what the arbiter
	// said of which.
	serial int
}

// liveVerdict is what the bubble takes of a press the widget had.
type liveVerdict struct {
	serial int
	action widget.BubbleAction
	// widget is a press the widget kept: its menu click is its own.
	widget bool
}

// liveAsk is what a widget asks to leave the bubble, a tap having let it.
type liveAsk struct {
	kind widget.ActionKind
	url  string
	// copying is copyText's, of text.
	copying bool
	text    string
}

// widgetLive is a widget alive: its host, its renderer and the backend
// that holds its fonts and pictures, and the driver that calls them.
type widgetLive struct {
	spec    widgetSpec
	key     widgetStorageKey
	host    *widget.Host
	r       *litehtml.Renderer
	backend *widgetBackend
	clock   widget.Clock
	ctx     context.Context
	// invalidate asks the window for a frame.
	invalidate func()
	// persist writes the localStorage area to the store.
	persist func(map[string]string)
	// compositing is on while the renderer gives the compositor's layers
	// (the driver's, and the boot's before it).
	compositing bool

	in   chan liveInput
	wake chan struct{}
	quit chan struct{}
	done chan struct{}
	once sync.Once

	// frameAsked is the script waiting for a frame; frameDue the window
	// having drawn one while the widget is seen; changed the renderer sent
	// something the document may have changed by.
	frameAsked, frameDue, changed atomic.Bool
	// shown is the window's word on the widget being on screen.
	shown atomic.Bool

	mu   sync.Mutex
	shot *widgetShot
	// ticking is the renderer wanting frames: an animation runs.
	ticking  bool
	verdicts []liveVerdict
	asks     []liveAsk
	// taps are the presses delivered that may still let a link or a copy
	// out, by when they expire; refused counts those asked without one.
	taps    []float64
	refused int
	cursor  pointer.Cursor
	// selection is the text the mouse selected in the widget.
	selection string
	// localDirty is localStorage committed and not yet written.
	localDirty bool
	closed     bool
	// seenAt is when the window last laid the widget out on screen.
	seenAt time.Time
	// stats of its frames: how many were painted, and the time they took.
	paints    int
	paintTook time.Duration
}

// widgetStorageKey is the message a widget's Web Storage belongs to, in its
// account's store.
type widgetStorageKey struct {
	store any
	key   model.MessageKey
}

// widgetStorages are the areas of Web Storage of the widgets met in this
// process: localStorage as the store keeps it and as the widgets changed it
// since, sessionStorage in memory only, until the client ends.
var widgetStorages = struct {
	sync.Mutex
	areas map[widgetStorageKey]*widget.Storage
	// crashes counts the widgets that stopped, by message, in a row.
	crashes map[widgetStorageKey]int
}{areas: map[widgetStorageKey]*widget.Storage{}, crashes: map[widgetStorageKey]int{}}

// storageOf is the Web Storage of k, from the message's own when it is met
// first.
func storageOf(k widgetStorageKey, kept map[string]string) widget.Storage {
	widgetStorages.Lock()
	defer widgetStorages.Unlock()
	s := widgetStorages.areas[k]
	if s == nil {
		s = &widget.Storage{Local: maps.Clone(kept), Session: map[string]string{}}
		widgetStorages.areas[k] = s
	}
	return widget.Storage{Local: maps.Clone(s.Local), Session: maps.Clone(s.Session)}
}

// commitStorage keeps an area the widget of k committed.
func commitStorage(k widgetStorageKey, area string, values map[string]string) {
	widgetStorages.Lock()
	defer widgetStorages.Unlock()
	s := widgetStorages.areas[k]
	if s == nil {
		s = &widget.Storage{}
		widgetStorages.areas[k] = s
	}
	switch area {
	case "local":
		s.Local = maps.Clone(values)
	case "session":
		s.Session = maps.Clone(values)
	}
}

// forgetStorage drops what is kept of k's Web Storage in memory: the
// message is gone.
func forgetStorage(k widgetStorageKey) {
	widgetStorages.Lock()
	defer widgetStorages.Unlock()
	delete(widgetStorages.areas, k)
	delete(widgetStorages.crashes, k)
}

// crashed counts a stop of k's widget; stoppedTooOften tells whether it
// stopped too often in this process to be booted alive again.
func crashed(k widgetStorageKey) {
	widgetStorages.Lock()
	defer widgetStorages.Unlock()
	widgetStorages.crashes[k]++
}

func stoppedTooOften(k widgetStorageKey) bool {
	widgetStorages.Lock()
	defer widgetStorages.Unlock()
	return widgetStorages.crashes[k] >= maxWidgetCrashes
}

// widgetPool is every widget alive in the process: the sandbox's budget is
// one for all the windows.
type widgetPool struct {
	mu   sync.Mutex
	live []*widgetLive
}

var livePool widgetPool

// liveSlot makes room for l among the widgets alive, and puts it there:
// false when all those alive are on screen. A warm one, the longest off
// screen, gives its room.
func liveSlot(l *widgetLive) bool {
	livePool.mu.Lock()
	var victim *widgetLive
	if len(livePool.live) >= maxLiveWidgets {
		for _, x := range livePool.live {
			if !x.shown.Load() && (victim == nil || x.seen().Before(victim.seen())) {
				victim = x
			}
		}
		if victim == nil {
			livePool.mu.Unlock()
			return false
		}
		livePool.remove(victim)
	}
	livePool.live = append(livePool.live, l)
	livePool.mu.Unlock()
	if victim != nil {
		victim.close()
	}
	return true
}

// remove takes l out of the pool; mu held.
func (pool *widgetPool) remove(l *widgetLive) {
	for i, x := range pool.live {
		if x == l {
			pool.live = append(pool.live[:i], pool.live[i+1:]...)
			return
		}
	}
}

// sweepLive lets go of the widgets off screen for longer than
// widgetWarmFor.
func sweepLive(now time.Time) {
	livePool.mu.Lock()
	var old []*widgetLive
	for i := 0; i < len(livePool.live); i++ {
		l := livePool.live[i]
		if !l.shown.Load() && now.Sub(l.seen()) > widgetWarmFor {
			old = append(old, l)
			livePool.live = append(livePool.live[:i], livePool.live[i+1:]...)
			i--
		}
	}
	livePool.mu.Unlock()
	for _, l := range old {
		l.close()
	}
}

// liveCount is how many widgets are alive.
func liveCount() int {
	livePool.mu.Lock()
	defer livePool.mu.Unlock()
	return len(livePool.live)
}

func (l *widgetLive) seen() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.seenAt
}

// liveOptions are what a page gives a widget it brings alive.
type liveOptions struct {
	key        widgetStorageKey
	kept       map[string]string
	clock      widget.Clock
	invalidate func()
	persist    func(map[string]string)
}

// errNoRoom is a widget not brought alive: all those alive are on screen.
var errNoRoom = errors.New("widgets: no room for another widget alive")

// bootLive boots a widget to stay alive, and its first state as bootWidget
// takes it; nil with the state's error when it could not.
func bootLive(spec widgetSpec, o liveOptions) (*widgetLive, *widgetShot) {
	started := time.Now()
	l := &widgetLive{
		spec: spec, key: o.key, clock: o.clock, ctx: context.Background(), invalidate: o.invalidate, persist: o.persist,
		in: make(chan liveInput, 256), wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{}),
		seenAt: time.Now(),
	}
	l.shown.Store(true)
	if !liveSlot(l) {
		return nil, &widgetShot{spec: spec, err: errNoRoom}
	}
	fail := func(shot *widgetShot) (*widgetLive, *widgetShot) {
		// No driver ran.
		close(l.done)
		l.close()
		return nil, shot
	}
	in, err := newWidgetInstance(spec, func(cfg *widget.Config) {
		cfg.Storage = storageOf(o.key, o.kept)
		cfg.Clock = o.clock
	})
	if err != nil {
		return fail(&widgetShot{spec: spec, err: err})
	}
	l.host, l.r, l.backend = in.host, in.r, in.backend
	// Animations of transform and opacity alone are moved by the view
	// (history_widget_layers.go), not drawn by the renderer at each frame.
	l.compositing = l.r.SetCompositing(l.ctx, true) == nil
	l.host.SetHooks(widget.Hooks{
		Rendered: func() { l.changed.Store(true); l.poke() },
		Frame:    func() { l.frameAsked.Store(true); l.ask() },
		Action: func(a widget.Action) {
			// Ready and haptics leave nothing: a desktop plays no haptics.
			if a.Kind == widget.ActionOpenLink || a.Kind == widget.ActionOpenTelegramLink {
				l.leave(liveAsk{kind: a.Kind, url: a.URL})
			}
		},
		CopyText: func(text string) { l.leave(liveAsk{copying: true, text: text}) },
		Storage:  l.storage,
		Changed:  func() { l.changed.Store(true); l.poke() },
	})
	l.host.Start()
	settleWidget(l.host)
	shot, err := l.paint()
	if err != nil {
		return fail(&widgetShot{spec: spec, err: err, stopped: err.Error()})
	}
	shot.boot = time.Since(started)
	if shot.stopped != "" {
		// It stopped as it booted: its last frame is all there is.
		crashed(o.key)
		close(l.done)
		l.close()
		return nil, shot
	}
	l.mu.Lock()
	l.shot = shot
	l.mu.Unlock()
	go l.run()
	return l, shot
}

// poke wakes the driver.
func (l *widgetLive) poke() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// ask wakes the window, for a frame while the widget is seen.
func (l *widgetLive) ask() {
	if l.shown.Load() && l.invalidate != nil {
		l.invalidate()
	}
}

// now is the time on the widget's clock, in ms.
func (l *widgetLive) now() float64 { return l.host.Now() }

// send hands the driver an input; a move is dropped when the driver is
// behind, the rest wait for room.
func (l *widgetLive) send(in liveInput) {
	if l.isClosed() {
		return
	}
	if in.kind == liveMove || in.kind == liveHover {
		select {
		case l.in <- in:
		default:
		}
		return
	}
	select {
	case l.in <- in:
	case <-l.quit:
	}
}

// frame is a display frame of the window while the widget is seen.
func (l *widgetLive) frame() {
	l.frameDue.Store(true)
	l.poke()
}

// wantsFrames tells whether the widget waits for display frames.
func (l *widgetLive) wantsFrames() bool {
	if l.frameAsked.Load() {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ticking
}

// setShown tells the widget whether the window shows it.
func (l *widgetLive) setShown(v bool, now time.Time) {
	if v {
		l.mu.Lock()
		l.seenAt = now
		l.mu.Unlock()
	}
	if l.shown.Swap(v) == v || l.host == nil {
		return
	}
	l.host.SetVisible(v)
	if !v {
		l.flushStorage()
	}
	l.poke()
}

// state is the last display list painted.
func (l *widgetLive) state() *widgetShot {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.shot
}

func (l *widgetLive) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

// close lets the widget go: its engine, its validator and its renderer,
// its localStorage written first. It does not wait.
func (l *widgetLive) close() {
	l.once.Do(func() {
		l.mu.Lock()
		l.closed = true
		l.mu.Unlock()
		close(l.quit)
		livePool.mu.Lock()
		livePool.remove(l)
		livePool.mu.Unlock()
		go func() {
			defer crash.Recover("widgets: letting a widget go", nil)
			if l.host != nil {
				l.flushStorage()
				l.host.Close()
				select {
				case <-l.host.Engine().Done():
				case <-time.After(widgetStopWait):
				}
			}
			// The driver ends before its renderer does.
			select {
			case <-l.done:
			case <-time.After(widgetStopWait):
			}
			if l.r != nil {
				l.r.Close(l.ctx)
			}
		}()
	})
}

// grant gives the widget, with give, one call that leaves the bubble for a
// press Go delivered and gave it, spent by the first such call within
// widgetTapFor; without give, takes back what an earlier press left.
func (l *widgetLive) grant(t float64, give bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.taps = l.taps[:0]
	if give {
		l.taps = append(l.taps, t+float64(widgetTapFor/time.Millisecond))
	}
}

// leave is a call of the widget's to leave the bubble, after the SDK's
// checks: it goes to the window only with a press Go delivered to spend.
func (l *widgetLive) leave(ask liveAsk) {
	now := l.now()
	l.mu.Lock()
	spent := false
	for len(l.taps) > 0 && !spent {
		spent = l.taps[0] >= now
		l.taps = l.taps[1:]
	}
	if !spent {
		l.refused++
		l.mu.Unlock()
		return
	}
	l.asks = append(l.asks, ask)
	l.mu.Unlock()
	if l.invalidate != nil {
		l.invalidate()
	}
}

// storage keeps an area the widget committed; localStorage is written to
// the store a little later.
func (l *widgetLive) storage(area string, values map[string]string) {
	commitStorage(l.key, area, values)
	if area != "local" {
		return
	}
	l.mu.Lock()
	first := !l.localDirty
	l.localDirty = true
	l.mu.Unlock()
	if first {
		time.AfterFunc(widgetStorageDelay, l.flushStorage)
	}
}

// flushStorage writes the localStorage area committed, if any.
func (l *widgetLive) flushStorage() {
	l.mu.Lock()
	dirty := l.localDirty
	l.localDirty = false
	l.mu.Unlock()
	if !dirty || l.persist == nil {
		return
	}
	l.persist(storageOf(l.key, nil).Local)
}

// run is the driver: input to the renderer and its answers to the host,
// the arbiter of presses, frames, and paints.
func (l *widgetLive) run() {
	defer close(l.done)
	defer crash.Recover("widgets: a widget alive", func(e *crash.Panic) {
		l.mu.Lock()
		if l.shot != nil {
			s := *l.shot
			s.stopped = e.Error()
			l.shot = &s
		}
		l.mu.Unlock()
		l.close()
		if l.invalidate != nil {
			l.invalidate()
		}
	})
	d := &liveDriver{l: l}
	var tick *time.Timer
	for {
		var tickC <-chan time.Time
		if tick != nil {
			tickC = tick.C
		}
		select {
		case <-l.quit:
			d.stopHoldTimer()
			return
		case in := <-l.in:
			d.input(in)
		case <-l.wake:
		case <-tickC:
			tick = nil
			d.tickDue = true
		}
		for more := true; more; {
			select {
			case in := <-l.in:
				d.input(in)
			default:
				more = false
			}
		}
		if err := d.step(); err != nil {
			l.fail(err)
			return
		}
		if st := l.host.State(); st.Died != "" {
			// Stopped: its last frame, frozen, is all there is; its instances
			// go.
			d.step()
			crashed(l.key)
			l.close()
			if l.invalidate != nil {
				l.invalidate()
			}
			return
		}
		if tick != nil {
			tick.Stop()
			tick = nil
		}
		if at, ok := d.nextTick(); ok {
			tick = time.NewTimer(at)
		}
	}
}

// fail ends a widget whose renderer failed: its last frame with the badge.
func (l *widgetLive) fail(err error) {
	l.mu.Lock()
	if l.shot != nil {
		s := *l.shot
		s.stopped = err.Error()
		l.shot = &s
	}
	l.mu.Unlock()
	crashed(l.key)
	l.close()
	if l.invalidate != nil {
		l.invalidate()
	}
}

// liveDriver is the driver's own state, on its goroutine.
type liveDriver struct {
	l       *widgetLive
	arbiter widget.GestureArbiter
	// press is the primary press open, its serial and pointer; cancelled
	// when the bubble took it.
	press struct {
		open, cancelled, mouse  bool
		serial, pointer, button int
		x, y                    float64
	}
	holdStop func() bool
	tickDue  bool
	ticked   bool
	// canvases is the backend's canvas serial the last paint saw: a batch
	// drawn since needs a paint, whether or not the document is dirty.
	canvases uint64
}

// input hands one input to the renderer, and its answers to the host.
func (d *liveDriver) input(in liveInput) {
	l := d.l
	r, ctx := l.r, l.ctx
	deliver := func(out []litehtml.Message, err error) []litehtml.Message {
		if err != nil {
			return nil
		}
		raw := make([]string, len(out))
		for i, m := range out {
			raw[i] = string(m.Raw)
		}
		l.host.Deliver(raw)
		return out
	}
	kind := widget.Touch
	if in.mouse {
		kind = widget.Mouse
	}
	switch in.kind {
	case livePress:
		if d.press.open && !d.press.cancelled {
			deliver(r.Pointer(ctx, litehtml.PointerCancel, d.press.x, d.press.y, d.press.pointer, true, d.press.mouse, 0, 0))
		}
		d.press.open, d.press.cancelled, d.press.mouse = true, false, in.mouse
		d.press.serial, d.press.pointer, d.press.button, d.press.x, d.press.y = in.serial, in.pointer, in.button, in.x, in.y
		// A press lets out what its own handlers ask for, not what an earlier
		// one left unspent; a mouse's from its pointerdown (sdk-v1.md §2.5).
		l.grant(in.t, in.mouse && in.button == 0)
		out := deliver(r.Pointer(ctx, litehtml.PointerDown, in.x, in.y, in.pointer, true, in.mouse, in.mods, in.button))
		v := d.arbiter.Down(in.t, in.x, in.y, claimIn(out), kind, in.button)
		if in.mouse && in.button == 2 && v.Owner == widget.OwnedByWidget {
			// Its own menu, under touch-action: none.
			l.grant(in.t, true)
		}
		d.verdict(v)
		d.hold()
	case liveMove:
		if !d.press.open || d.press.cancelled || in.pointer != d.press.pointer {
			return
		}
		d.press.x, d.press.y = in.x, in.y
		deliver(r.Pointer(ctx, litehtml.PointerMove, in.x, in.y, in.pointer, true, in.mouse, in.mods, d.press.button))
		if v, ok := d.arbiter.Move(in.t, in.x, in.y); ok {
			d.verdict(v)
		}
	case liveRelease:
		if !d.press.open || in.pointer != d.press.pointer {
			return
		}
		d.press.open = false
		d.stopHoldTimer()
		if d.press.cancelled {
			return
		}
		// The arbiter first: a finger's press lets a link out from its
		// pointerup, before the widget's handlers of it run.
		v, ok := d.arbiter.Up(in.t, in.x, in.y)
		if ok && v.Owner == widget.OwnedByWidget && !v.Cancel && !in.mouse {
			l.grant(in.t, true)
		}
		deliver(r.Pointer(ctx, litehtml.PointerUp, in.x, in.y, in.pointer, true, in.mouse, in.mods, d.press.button))
		if ok {
			d.verdict(v)
		}
		if in.mouse {
			if text, err := r.SelectedText(ctx); err == nil {
				l.mu.Lock()
				l.selection = text
				l.mu.Unlock()
			}
		}
	case liveCancel:
		if !d.press.open || in.pointer != d.press.pointer {
			return
		}
		d.press.open = false
		d.stopHoldTimer()
		d.arbiter.Cancel()
		if !d.press.cancelled {
			deliver(r.Pointer(ctx, litehtml.PointerCancel, d.press.x, d.press.y, in.pointer, true, in.mouse, 0, 0))
		}
	case liveHold:
		if !d.press.open || in.serial != d.press.serial {
			return
		}
		if v, ok := d.arbiter.Tick(in.t); ok {
			d.verdict(v)
		}
	case liveClearSelection:
		r.ClearSelection(ctx)
		l.changed.Store(true)
	case liveHover, liveLeave:
		deliver(r.Hover(ctx, in.kind == liveLeave, in.x, in.y, in.mods))
		if c, err := r.Cursor(ctx); err == nil {
			l.mu.Lock()
			l.cursor = widgetCursor(c)
			l.mu.Unlock()
		}
	}
}

// claimIn is the claim the renderer made of a press, in its answers to the
// pointerdown: none when it made none.
func claimIn(out []litehtml.Message) widget.Claim {
	for _, m := range out {
		if m.Type != "gesture" {
			continue
		}
		var c struct {
			X    bool `json:"x"`
			Hold bool `json:"hold"`
		}
		if json.Unmarshal(m.Raw, &c) == nil {
			return widget.Claim{X: c.X, Hold: c.Hold}
		}
	}
	return widget.Claim{}
}

// verdict acts on the arbiter's word: a press the bubble takes ends for the
// widget with pointercancel, and the window opens the menu it asks for.
func (d *liveDriver) verdict(v widget.Verdict) {
	l := d.l
	if v.Cancel && d.press.open && !d.press.cancelled {
		d.press.cancelled = true
		d.stopHoldTimer()
		out, err := l.r.Pointer(l.ctx, litehtml.PointerCancel, d.press.x, d.press.y, d.press.pointer, true, d.press.mouse, 0, 0)
		if err == nil {
			raw := make([]string, len(out))
			for i, m := range out {
				raw[i] = string(m.Raw)
			}
			l.host.Deliver(raw)
		}
	}
	if v.Cancel || v.Gesture == widget.MenuClick || v.Owner == widget.OwnedByBubble && v.Action == widget.Menu {
		l.mu.Lock()
		l.verdicts = append(l.verdicts, liveVerdict{serial: d.press.serial, action: v.Action, widget: v.Owner == widget.OwnedByWidget})
		l.mu.Unlock()
		if l.invalidate != nil {
			l.invalidate()
		}
	}
}

// hold sets the hold's timer of the press open, on the widget's clock.
func (d *liveDriver) hold() {
	d.stopHoldTimer()
	at, ok := d.arbiter.HoldDeadline()
	if !ok {
		return
	}
	l, serial := d.l, d.press.serial
	clock := l.clock
	if clock == nil {
		clock = systemWidgetClock{}
	}
	wait := time.Duration((at - l.now()) * float64(time.Millisecond))
	d.holdStop = clock.AfterFunc(max(wait, 0), func() {
		l.send(liveInput{kind: liveHold, t: l.now(), serial: serial})
	})
}

func (d *liveDriver) stopHoldTimer() {
	if d.holdStop != nil {
		d.holdStop()
		d.holdStop = nil
	}
}

// step answers a frame, ticks the renderer, and paints what changed.
func (d *liveDriver) step() error {
	l := d.l
	seen := l.shown.Load()
	if l.frameDue.Swap(false) && seen {
		if l.frameAsked.Swap(false) {
			l.host.AnswerFrame()
		}
		d.tickDue = true
	}
	if d.tickDue && seen {
		d.tickDue = false
		out, err := l.r.Tick(l.ctx)
		if err != nil {
			return err
		}
		raw := make([]string, len(out))
		for i, m := range out {
			raw[i] = string(m.Raw)
		}
		l.host.Deliver(raw)
		d.ticked = true
	}
	wants, err := l.r.WantsTick(l.ctx)
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.ticking = wants && seen
	l.mu.Unlock()
	changed := l.changed.Swap(false) || d.ticked
	d.ticked = false
	if !changed {
		return nil
	}
	dirty, err := l.r.Dirty(l.ctx)
	if err != nil {
		return err
	}
	if cs := l.backend.canvasSerial.Load(); cs != d.canvases {
		d.canvases, dirty = cs, true
	}
	st := l.host.State()
	if !dirty && (l.state() == nil || l.state().stopped == st.Died) {
		return nil
	}
	shot, err := l.paint()
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.shot = shot
	l.mu.Unlock()
	if l.invalidate != nil {
		l.invalidate()
	}
	return nil
}

// nextTick is when the renderer wants a frame of its own, an animation's
// delay or a coalesced move, while the widget is seen.
func (d *liveDriver) nextTick() (time.Duration, bool) {
	l := d.l
	if !l.shown.Load() {
		return 0, false
	}
	at, ok, err := l.r.NextTickIn(l.ctx)
	if err != nil || !ok {
		return 0, false
	}
	return at, true
}

// paint takes the renderer's display list and size, as a state to draw.
func (l *widgetLive) paint() (*widgetShot, error) {
	started := time.Now()
	list, err := l.r.Paint(l.ctx)
	if err != nil {
		return nil, err
	}
	var layers *widgetLayers
	if l.compositing {
		var prev *widgetLayers
		if last := l.state(); last != nil {
			prev = last.layers
		}
		layers, err = l.composition(prev)
		if errors.Is(err, errTooManyLayers) {
			// The renderer's frames draw what so many layers would.
			l.compositing = false
			if err = l.r.SetCompositing(l.ctx, false); err == nil {
				list, err = l.r.Paint(l.ctx)
			}
			layers = nil
		}
		if err != nil {
			return nil, err
		}
	}
	w, h, err := l.r.Size(l.ctx)
	if err != nil {
		return nil, err
	}
	st := l.host.State()
	shot := &widgetShot{spec: l.spec, backend: l.backend, list: list, layers: layers, width: w,
		height: min(max(h, model.WidgetMinHeight), model.WidgetMaxHeight), stopped: st.Died, anchor: st.Anchor}
	l.mu.Lock()
	l.paints++
	l.paintTook += time.Since(started)
	l.mu.Unlock()
	return shot, nil
}

// widgetCursor is the pointer's cursor for a CSS cursor.
func widgetCursor(css string) pointer.Cursor {
	switch css {
	case "pointer":
		return pointer.CursorPointer
	case "text", "vertical-text":
		return pointer.CursorText
	case "grab":
		return pointer.CursorGrab
	case "grabbing", "move", "all-scroll":
		return pointer.CursorGrab
	case "not-allowed", "no-drop":
		return pointer.CursorNotAllowed
	case "crosshair":
		return pointer.CursorCrosshair
	case "col-resize", "ew-resize", "e-resize", "w-resize":
		return pointer.CursorColResize
	case "row-resize", "ns-resize", "n-resize", "s-resize":
		return pointer.CursorRowResize
	case "wait", "progress":
		return pointer.CursorWait
	}
	return pointer.CursorDefault
}

// widgetMods are the keys held, as the renderer takes them.
func widgetMods(m key.Modifiers) litehtml.Modifiers {
	var out litehtml.Modifiers
	if m.Contain(key.ModAlt) {
		out |= litehtml.Alt
	}
	if m.Contain(key.ModCtrl) {
		out |= litehtml.Ctrl
	}
	if m.Contain(key.ModCommand) || m.Contain(key.ModSuper) {
		out |= litehtml.Meta
	}
	if m.Contain(key.ModShift) {
		out |= litehtml.Shift
	}
	return out
}

// systemWidgetClock is the system's clock, as the engine's when it is given
// none: what the hold's timer runs on in the client.
type systemWidgetClock struct{}

func (systemWidgetClock) Now() time.Duration { return 0 }

func (systemWidgetClock) AfterFunc(d time.Duration, f func()) func() bool {
	return time.AfterFunc(d, f).Stop
}

// liveStats are what a widget alive drew, for the tests and the docs.
func (l *widgetLive) liveStats() (paints int, took time.Duration, refused int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.paints, l.paintTook, l.refused
}
