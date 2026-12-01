// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"komarugram/internal/crash"
	"komarugram/pkg/quickjs"
)

// SafeArea is what the client draws over the widget, in CSS px: with no
// caption below it, the message's time over its bottom corner (Bottom is
// the band's height, CornerRight, or CornerLeft in a right-to-left
// interface, the width of the corner the time takes). With a caption
// everything is 0. The renderer and the shim keep an inset of 0–64 and a
// corner of 0–200.
type SafeArea struct {
	Top, Right, Bottom, Left, CornerLeft, CornerRight float64
}

func (a SafeArea) json() value {
	o := object()
	for _, f := range []struct {
		k string
		v float64
	}{{"top", a.Top}, {"right", a.Right}, {"bottom", a.Bottom}, {"left", a.Left}, {"cornerLeft", a.CornerLeft}, {"cornerRight", a.CornerRight}} {
		v := f.v
		if math.IsNaN(v) || math.IsInf(v, 0) {
			v = 0
		}
		o.set(f.k, num(v))
	}
	return o
}

// Config is what a widget starts with: widget-sandbox's SandboxConfig.
// Start from DefaultConfig.
type Config struct {
	// CPULimit is the longest a task of the widget's script may run without
	// a break; past it the widget is stopped.
	CPULimit time.Duration
	// CPUQuota is the script's time in each CPUQuotaWindow; past it timers
	// and frames wait, and are never dropped.
	CPUQuota, CPUQuotaWindow time.Duration
	// CPUKillAfter stops a widget throttled this long without a break; 0
	// never does.
	CPUKillAfter time.Duration
	// MainThreadQuota is the host's own work for the widget in each window:
	// what its layout queries block and the modelled cost of its ops.
	MainThreadQuota time.Duration
	// MaxTimers is the live timers a widget may hold.
	MaxTimers int
	// Hidden starts the widget off screen: no frames, timers at 1 Hz.
	Hidden bool
	// Width, Height and DPR are the viewport's.
	Width, Height, DPR float64
	// Theme is "light" or "dark"; ThemeParams the chat's palette, of which
	// the 15 theme keys with #rrggbb values pass.
	Theme       string
	ThemeParams map[string]string
	// Tokens are the bubble's button and text tokens, for the renderer.
	Tokens Tokens
	// StoppedLabel is the text of the badge the renderer draws over the
	// last frame of a widget that stopped, in the client's language;
	// "Widget stopped" when empty.
	StoppedLabel string
	// Locale is the client's language, BCP 47; en-US when malformed.
	Locale   string
	SafeArea SafeArea
	// Storage is the message's Web Storage as the client keeps it; an area
	// over the quota drops the whole preload.
	Storage Storage
	// Data is the bot's data at the start.
	Data    Data
	Message Message
	// Compat is the policy before widget-sandbox's hardening, for tests and
	// tools; strict otherwise: privileged calls need a tap, counted caps
	// stop the widget.
	Compat bool
	// Features are the opt-in wire forms of the protocol; this glue honours
	// webAnimations, noInPlaceText, noAttrFast and noCanvasRect.
	Features []string
	// Intl answers the widget's Intl; nil is BasicIntl.
	Intl Intl
	// Clock is the engine's; nil is the system's.
	Clock Clock
}

// DefaultConfig is Telegram's: 500 ms a task, 300 ms of each second, 64
// timers, a viewport of 400×300.
func DefaultConfig() Config {
	return Config{
		CPULimit: 500 * time.Millisecond, CPUQuota: 300 * time.Millisecond, CPUQuotaWindow: time.Second,
		MainThreadQuota: 100 * time.Millisecond, MaxTimers: 64,
		Width: 400, Height: 300, DPR: 1, Theme: "light", Locale: defaultLocale,
		Features: []string{"webAnimations"},
	}
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// Stats are what an engine reports of itself.
type Stats struct {
	// JSTime is the script's time in its tasks; ValidatorTime the
	// validator's on its messages, charged to the same quota.
	JSTime, ValidatorTime time.Duration
	Tasks                 int
	// Memory is the script's heap at the last look, at most once a second.
	Memory                 int
	Ops, Queries           int
	QueryTime              time.Duration
	QueryCacheHits, Missed int
	ThrottledTasks         int
	// Window is the time charged in the quota's window at the report.
	Window time.Duration
}

// Delegate is the engine's host. Its methods are called on the engine's
// goroutine, one at a time, and what they are given came from the widget's
// script: untrusted, every byte of it. Ops, queries, listeners, the keys of
// preventDefault and animations must pass the validator before a renderer
// sees them; the bridge's calls (Action, ResizeAnchor, WatchPublicData,
// Storage, Request, Wallet, CopyText) have passed the SDK's checks here.
type Delegate interface {
	// Ops is a batch of mutations. A reason returned stops the widget at
	// once: a counted cap the validator saw passed.
	Ops(e *Engine, ops string) (stop string)
	// Query is a layout query; it blocks the widget's script until
	// answered. binary is the image data of getImageData.
	Query(e *Engine, query string) (answer string, binary []byte)
	Listen(e *Engine, types string)
	PreventDefault(e *Engine, keys string)
	Anim(e *Engine, anims string)
	RequestFrame(e *Engine)
	Log(e *Engine, level, text string)
	Diag(e *Engine, kind, detail string)
	// Action is a call that passed every check: its arguments, the tap for
	// a link, the haptics' limit.
	Action(e *Engine, a Action)
	// ResizeAnchor is the edge of the bubble that stays put when the
	// widget's height changes, "top" until the widget says.
	ResizeAnchor(e *Engine, edge string)
	// WatchPublicData is whether the widget watches its shared public data.
	WatchPublicData(e *Engine, on bool)
	// Storage is the new content of an area ("local", "session") at the end
	// of a task that changed it, within the quota.
	Storage(e *Engine, area string, values map[string]string)
	// Request is a request that passed its checks and the gate: send it to
	// the bot and respond once, from any goroutine. Until then every other
	// request of the widget is BUSY.
	Request(e *Engine, r Request, respond Responder)
	// Wallet is a wallet call that passed its checks and the gate.
	Wallet(e *Engine, c WalletCall, respond Responder)
	// CopyText is a text of 1–256 UTF-16 code units to copy, on a tap.
	CopyText(e *Engine, text string)
	Loaded(e *Engine)
	Stats(e *Engine, s Stats)
	// Died is the widget stopped: by a limit, its engine failing, or
	// Close ("terminated").
	Died(e *Engine, reason string)
}

// Responder completes a request, once, from any goroutine; calls after the
// first, and after the engine is gone, are ignored.
type Responder struct {
	settle func(*Outcome)
}

// Respond hands the client's outcome to the widget.
func (r Responder) Respond(o Outcome) { r.settle(&o) }

// Unsupported is a client that handles no requests: the widget gets
// NOT_ALLOWED.
func (r Responder) Unsupported() { r.settle(nil) }

// Engine runs one widget's script: the fifth copy of widget-sandbox's
// SandboxEngine (worker.ts, SandboxEngine.swift, SandboxEngine.kt,
// sandbox_engine.cpp), in an instance of pkg/quickjs of its own. The script
// has one way out, __host(kind, arg), and everything it sends that way is
// checked here as a stranger's: it drives the widget's tasks, timers and
// frames, keeps it to its CPU budget and to what an unseen widget may do,
// and hands its host only what passed the SDK's policy.
//
// An engine has a goroutine of its own, which every call into the script
// and every Delegate call runs on: a script that hangs the engine (see
// pkg/quickjs on what bounds it) holds that goroutine, never a window's.
// Its methods may be called from any goroutine and return at once.
type Engine struct {
	rt    *Runtime
	html  string
	cfg   Config
	d     Delegate
	clock Clock
	intl  Intl
	ctx   context.Context

	// The goroutine's queue.
	mu      sync.Mutex
	queue   []func()
	running bool
	closed  bool
	signal  chan struct{}
	idle    *sync.Cond
	done    chan struct{}
	// closing is Close called: an interrupt from then on is not a limit.
	closing atomic.Bool
	// live is the script's context while it answers, for Close.
	live atomic.Pointer[quickjs.Context]

	// The rest is the engine goroutine's.
	js         *quickjs.Context
	dead       bool
	started    bool
	stats      Stats
	timers     timers
	jsTimers   map[int]*scheduled
	lastBinary []byte

	lastStatsPost, lastMemCheck float64
	trailingStats               *scheduled
	timerLimitReported          bool

	visible      bool
	frameWanted  bool
	deferred     []deferredTask
	wakeTimer    *scheduled
	wakeAt       float64
	hiddenTickAt float64

	budget, mainBudget *cpuBudget
	currentSliceMs     float64
	currentKind        string
	// deadline is the task's, on the wall clock; excluded is the time in it
	// the host took (the validator, layout queries), which is not the
	// script's.
	deadline           time.Time
	excluded           time.Duration
	taskQueryMs        float64
	taskQueries        int
	taskOpsCostMs      float64
	queryLimit         string
	lastThrottleDiag   float64
	throttledSinceDiag map[string]int
	pendingBeforeBoot  []deferredTask

	// A gesture's task is running (0 outside one): one gesture unlocks one
	// privileged call.
	activeGesture, consumedGesture int
	blockedBridgeReported          int
	rejectedBridgeReported         int
	rejectedStorageReported        int
	blockedRequestsReported        int
	previewBlockedReported         int
	haptics                        hapticGate
	requests                       requestGate
	heldRequest                    *heldRequest
}

type deferredTask struct{ kind, arg string }

type heldRequest struct {
	id   int64
	data string
}

// The longest a timer may be set for, as a browser's.
const maxTimerDelaySeconds = 86400

// hideHostGlobals takes the host's functions and the shim's dispatcher off
// the global object before the widget's code runs: the bundle keeps its own
// references to them.
const hideHostGlobals = "(function(g){for(const n of ['__host','__hostBinary','__hostCanvas','__hostOps','__twDispatch'])if(!delete g[n])throw new Error(n);})(globalThis);"

// NewEngine makes the engine of a widget's HTML; Start boots it.
func (rt *Runtime) NewEngine(html string, cfg Config, d Delegate) *Engine {
	if cfg.Clock == nil {
		cfg.Clock = systemClock{time.Now()}
	}
	if cfg.Intl == nil {
		cfg.Intl = BasicIntl{}
	}
	// A preview asks nothing, whatever the flags say; the wallet only where
	// the widget may ask the bot.
	if cfg.Message.Preview {
		cfg.Message.IsCopy, cfg.Message.CanQuery, cfg.Message.BackgroundQuery = false, false, false
	}
	cfg.Message.Wallet = cfg.Message.Wallet && cfg.Message.CanQuery
	e := &Engine{
		rt: rt, html: html, cfg: cfg, d: d, clock: cfg.Clock, intl: cfg.Intl, ctx: context.Background(),
		signal: make(chan struct{}, 1), done: make(chan struct{}),
		jsTimers: map[int]*scheduled{}, visible: !cfg.Hidden, wakeAt: math.Inf(1),
		budget:             newCPUBudget(ms(cfg.CPULimit), ms(cfg.CPUQuota), ms(cfg.CPUQuotaWindow), ms(cfg.CPUKillAfter)),
		mainBudget:         newCPUBudget(ms(cfg.CPULimit), ms(cfg.MainThreadQuota), ms(cfg.CPUQuotaWindow), 0),
		currentKind:        "boot",
		lastThrottleDiag:   math.Inf(-1),
		throttledSinceDiag: map[string]int{},
		haptics:            newHapticGate(),
	}
	e.idle = sync.NewCond(&e.mu)
	go e.loop()
	return e
}

// now is the engine's clock in ms.
func (e *Engine) now() float64 { return ms(e.clock.Now()) }

// coarse is a widget's clock: in steps of 100 µs, as a browser's
// performance.now, so that it cannot time the caches of other widgets.
func coarse(ms float64) float64 { return math.Floor(ms/0.1) * 0.1 }

// ───── the goroutine ─────

func (e *Engine) loop() {
	defer close(e.done)
	for {
		e.mu.Lock()
		for len(e.queue) == 0 && !e.closed {
			e.running = false
			e.idle.Broadcast()
			e.mu.Unlock()
			<-e.signal
			e.mu.Lock()
		}
		if len(e.queue) == 0 {
			e.running = false
			e.idle.Broadcast()
			e.mu.Unlock()
			e.shutdown()
			return
		}
		f := e.queue[0]
		e.queue[0] = nil
		e.queue = e.queue[1:]
		e.running = true
		e.mu.Unlock()
		if p := crash.Guard("widget: the engine", f); p != nil {
			// The glue's own bug: the widget stops, the program goes on.
			e.kill("the host failed: " + fmt.Sprint(p.Value))
		}
	}
}

// post has the engine's goroutine call f; after Close nothing is.
func (e *Engine) post(f func()) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.queue = append(e.queue, f)
	e.mu.Unlock()
	select {
	case e.signal <- struct{}{}:
	default:
	}
}

// sync calls f on the engine's goroutine and waits for it; false after
// Close.
func (e *Engine) sync(f func()) bool {
	ran := make(chan struct{})
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		return false
	}
	e.post(func() { defer close(ran); f() })
	select {
	case <-ran:
		return true
	case <-e.done:
		return false
	}
}

func (e *Engine) shutdown() {
	e.clearTimers()
	if e.js != nil {
		e.js.Close(e.ctx)
		e.js = nil
		e.live.Store(nil)
	}
}

// Start boots the widget.
func (e *Engine) Start() { e.post(e.boot) }

// Close stops the widget ("terminated") and lets its engine go. It does not
// wait for a task that is running: the task is interrupted, and the engine
// goes when it ends.
func (e *Engine) Close() {
	e.closing.Store(true)
	if js := e.live.Load(); js != nil {
		js.Interrupt()
	}
	e.post(func() { e.kill("terminated") })
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	select {
	case e.signal <- struct{}{}:
	default:
	}
}

// Done is closed once the engine is gone.
func (e *Engine) Done() <-chan struct{} { return e.done }

// Stop stops the widget with reason, as a limit does: a paint limit the
// renderer reports.
func (e *Engine) Stop(reason string) { e.post(func() { e.stop(reason) }) }

// stop is Stop on the engine's goroutine, from inside a task: the task is
// interrupted at the script's next poll, and nothing more of it reaches the
// host meanwhile.
func (e *Engine) stop(reason string) {
	if e.dead {
		return
	}
	e.kill(reason)
}

// ───── lifecycle ─────

func (e *Engine) boot() {
	if e.started || e.dead {
		return
	}
	e.started = true
	if e.closing.Load() {
		e.kill("terminated")
		return
	}
	js, err := e.rt.widgets.NewContext(e.ctx)
	if err != nil {
		e.kill("the engine failed to start: " + err.Error())
		return
	}
	e.js = js
	e.live.Store(js)
	for name, f := range map[string]quickjs.HostFunc{"__host": e.hostFunc, "__hostBinary": e.hostBinary} {
		if err := js.Register(e.ctx, name, f); err != nil {
			e.kill("the engine failed to start: " + err.Error())
			return
		}
	}
	e.task("boot", ms(e.cfg.CPULimit), func() {
		started := time.Now()
		// A budget of its own for our own bundle: its time is not the widget's.
		e.js.SetDeadline(started.Add(max(e.cfg.CPULimit, 5*time.Second)))
		how := e.evalBundle()
		e.excluded += time.Since(started)
		// Fail closed: a runtime whose shim did not load whole never runs the widget's code.
		if how == "failed" {
			e.kill("sandbox bundle failed to load")
			return
		}
		hidden, err := e.js.Capture(e.ctx, "__twDispatch")
		if err == nil && hidden {
			_, err = e.js.Eval(e.ctx, "hide-host.js", hideHostGlobals)
		}
		if err != nil || !hidden {
			e.kill("sandbox bundle failed to load")
			return
		}
		e.d.Diag(e, "boot", fmt.Sprintf("sandbox bundle eval %d ms (%s)", time.Since(started).Milliseconds(), how))
		e.resetDeadline()
		e.callTw("boot", e.bootJSON())
	})
	e.task("boot", ms(e.cfg.CPULimit), func() { e.callTw("loaded", "") })
	if !e.dead {
		e.d.Loaded(e)
	}
	e.postStats(true)
	queued := e.pendingBeforeBoot
	e.pendingBeforeBoot = nil
	for _, q := range queued {
		if !e.dead {
			e.dispatch(q.kind, q.arg)
		}
	}
}

// bootJSON is the shim's boot: the widget's HTML and its config, every
// value of the client's checked as at any time.
func (e *Engine) bootJSON() string {
	c := e.cfg
	config := object()
	config.set("memoryLimitBytes", num(float64(e.rt.limits.Heap))).
		set("cpuLimitMs", num(ms(c.CPULimit))).set("cpuQuotaMs", num(ms(c.CPUQuota))).set("cpuQuotaWindowMs", num(ms(c.CPUQuotaWindow))).
		set("cpuKillAfterMs", num(ms(c.CPUKillAfter))).set("mainThreadQuotaMs", num(ms(c.MainThreadQuota))).set("maxTimers", num(float64(c.MaxTimers)))
	policy := "strict"
	if c.Compat {
		policy = "compat"
	}
	viewport := object()
	viewport.set("innerWidth", num(c.Width)).set("innerHeight", num(c.Height)).set("dpr", num(c.DPR))
	locale, ok := checkLocale(c.Locale)
	if !ok {
		locale = defaultLocale
	}
	config.set("policy", str(policy)).set("visible", boolean(e.visible)).set("viewport", viewport).set("theme", str(c.Theme)).
		set("themeParams", themeParamsJSON(checkThemeParams(c.ThemeParams))).set("locale", str(locale)).
		set("contentSafeArea", c.SafeArea.json()).set("profile", num(profileVersion))
	// A preview has no message yet: no storage of its own.
	storage := object()
	if !c.Message.Preview {
		var accepted bool
		if storage, accepted = storagePreloadJSON(c.Storage); !accepted {
			e.d.Diag(e, "storage-rejected", fmt.Sprintf("the preload is not { local, session } objects of strings within %d bytes each; the widget starts with empty storage", storageQuotaBytes))
		}
	}
	config.set("storage", storage)
	// A copy gets no chat data and no chat type: the bot learns nothing of
	// where its widget was forwarded. The viewer only where the widget may
	// send requests.
	m := c.Message
	e.putData(&config, checkData(c.Data, m.IsCopy))
	config.set("isCopy", boolean(m.IsCopy)).set("canQuery", boolean(m.CanQuery)).set("isPreview", boolean(m.Preview))
	chatType := value{}
	if t, ok := checkChatType(m.ChatType); ok && !m.Preview && !m.IsCopy {
		chatType = str(t)
	}
	config.set("chatType", chatType)
	var viewer checkedViewer
	if !m.Preview && m.CanQuery {
		viewer = checkViewer(m.Viewer)
	}
	v := value{}
	if viewer.viewer != nil {
		v = viewerJSON(*viewer.viewer)
	}
	config.set("viewer", v).set("wallet", boolean(m.Wallet))
	for _, field := range viewer.rejected {
		e.d.Diag(e, "data-rejected", "viewer."+field+": "+viewerFieldRule(field)+"; the widget does not see it")
	}
	// Only what this glue implements: canvasWords, binaryOps and
	// morphUpdates need host functions it has not.
	features := array()
	for _, f := range c.Features {
		switch f {
		case "webAnimations", "noInPlaceText", "noAttrFast", "noCanvasRect":
			features.push(str(f))
		}
	}
	config.set("features", features)
	boot := object()
	boot.set("html", str(e.html)).set("config", config)
	return boot.String()
}

// evalBundle loads the shim from its bytecode when it matches the source,
// else from the source: "bytecode", "source", or "failed".
func (e *Engine) evalBundle() string {
	b := e.rt.bundles
	if why := b.refusal(); why != "" {
		e.d.Diag(e, "bundle-mismatch", why)
		return "failed"
	}
	_, err := e.js.EvalBytecode(e.ctx, b.sandboxBytecode, b.sandboxSource)
	if err == nil {
		return "bytecode"
	}
	var thrown *quickjs.Error
	if !errors.As(err, &thrown) {
		e.handleError(err, "sandbox-bundle.js")
		return "failed"
	}
	first, _, _ := strings.Cut(thrown.Message, "\n")
	e.d.Diag(e, "bytecode", "sandbox-bundle.js: falling back to source — "+first)
	if _, err := e.js.Eval(e.ctx, "sandbox-bundle.js", string(b.sandboxSource)); err != nil {
		e.handleError(err, "sandbox-bundle.js")
		return "failed"
	}
	return "source"
}

// ───── inputs from the host ─────

// Event is an input event of the renderer, untrusted. A preview takes none.
func (e *Engine) Event(json string) {
	if !e.cfg.Message.Preview {
		e.enqueue("event", json)
	}
}

// ActivationEvent is a real input of the user (a press, a click), every
// event of one physical gesture with the same increasing gesture number.
func (e *Engine) ActivationEvent(json string, gesture int) {
	if !e.cfg.Message.Preview {
		e.enqueue("activation:"+strconv.Itoa(gesture), json)
	}
}

// Frame is an animation frame at time, in ms.
func (e *Engine) Frame(time float64) { e.enqueue("frame", jsonNumberText(coarse(time))) }

// Viewport is the widget's size changing.
func (e *Engine) Viewport(width, height, dpr float64) {
	v := object()
	v.set("innerWidth", num(width)).set("innerHeight", num(height)).set("dpr", num(dpr))
	e.enqueue("viewport", v.String())
}

// Resize is the renderer's entries of observed elements resized.
func (e *Engine) Resize(entries string) { e.enqueue("resize", entries) }

// Theme is the chat's theme changing: the scheme and the palette, checked.
func (e *Engine) Theme(scheme string, params map[string]string) {
	t := object()
	t.set("theme", str(scheme)).set("themeParams", themeParamsJSON(checkThemeParams(params)))
	e.enqueue("theme", t.String())
}

// SetSafeArea is what the client draws over the widget changing.
func (e *Engine) SetSafeArea(a SafeArea) {
	e.post(func() {
		if e.dead {
			return
		}
		if e.js == nil {
			e.cfg.SafeArea = a
			return
		}
		e.input("safeArea", a.json().String())
	})
}

// SetData is the bot's data changing: the full state of both strings,
// checked as at the start. The widget hears of each that differs.
func (e *Engine) SetData(d Data) {
	checked := checkData(d, e.cfg.Message.IsCopy)
	e.post(func() {
		if e.dead {
			return
		}
		ev := object()
		ev.set("type", str("data"))
		e.putData(&ev, checked)
		e.input("bridge", ev.String())
	})
}

func (e *Engine) putData(o *value, c checkedData) {
	o.set("chatData", orNull(c.chatData)).set("publicData", orNull(c.publicData))
	if len(c.rejected) > 0 {
		e.d.Diag(e, "data-rejected", fmt.Sprintf("%s: not text of at most %d bytes (UTF-8, no NUL); the widget sees null", strings.Join(c.rejected, " and "), maxWidgetDataBytes))
	}
}

// PressBegan and PressEnded are the renderer's primary press, trusted input
// only: haptics pass while it is down and 5 s after.
func (e *Engine) PressBegan() {
	at := e.now()
	e.post(func() { e.haptics.press(at) })
}

func (e *Engine) PressEnded() {
	at := e.now()
	e.post(func() { e.haptics.release(at) })
}

// SetVisible is whether the widget is on screen: the host knows, the
// sandbox does not.
func (e *Engine) SetVisible(v bool) {
	e.post(func() {
		if e.dead || e.visible == v {
			return
		}
		e.visible = v
		// It appeared: the request it made off screen goes out now.
		if v && e.requests.show(e.now()) && e.heldRequest != nil {
			held := *e.heldRequest
			e.heldRequest = nil
			e.deliverRequest(held.id, held.data, false)
		}
		if e.js == nil {
			return
		}
		e.dispatch("visibility", `{"visible":`+strconv.FormatBool(v)+`}`)
		if v {
			if e.frameWanted {
				e.frameWanted = false
				e.d.RequestFrame(e)
			}
			if len(e.deferred) > 0 {
				e.wake()
			}
		}
	})
}

// ChargeValidator records the validator's time on the widget's messages
// against its quota.
func (e *Engine) ChargeValidator(d time.Duration) { e.post(func() { e.chargeValidator(d) }) }

func (e *Engine) chargeValidator(d time.Duration) {
	if !(d > 0) || e.dead {
		return
	}
	now := e.now()
	e.budget.record(ms(d), now)
	e.stats.ValidatorTime += d
	e.stats.Window = time.Duration(e.budget.used(now) * float64(time.Millisecond))
	e.postStats(false)
}

// Probe evaluates trusted code in the widget's context and returns its
// string, or the error's text. For tests.
func (e *Engine) Probe(code string) string {
	out := "ERROR no runtime"
	e.sync(func() {
		if e.js == nil || e.dead {
			return
		}
		e.js.SetDeadline(time.Now().Add(5 * time.Second))
		v, err := e.js.Eval(e.ctx, "probe.js", "(function(){ try { return String("+code+"); } catch (e) { return 'THREW ' + e; } })()")
		switch {
		case err != nil:
			out = "ERROR " + err.Error()
		case v.Kind == quickjs.String:
			out = v.Text
		case v.Kind == quickjs.Number:
			out = jsonNumberText(v.Num)
		default:
			out = "undefined"
		}
	})
	return out
}

func (e *Engine) enqueue(kind, arg string) { e.post(func() { e.input(kind, arg) }) }

// input is buffered before boot; a frame of a hidden widget is dropped,
// and its callbacks wait for the next frame it is seen in.
func (e *Engine) input(kind, arg string) {
	if e.dead {
		return
	}
	if e.js == nil {
		e.pendingBeforeBoot = append(e.pendingBeforeBoot, deferredTask{kind, arg})
		return
	}
	if kind == "frame" && !e.visible {
		e.frameWanted = true
		return
	}
	e.dispatch(kind, arg)
}

// dispatch runs a task for an input if the quota and the main-thread
// window allow, and defers it otherwise (false). Events and visibility
// always run.
func (e *Engine) dispatch(kind, arg string) bool {
	if e.dead {
		return true
	}
	if g, ok := strings.CutPrefix(kind, "activation:"); ok {
		gesture, _ := strconv.Atoi(g)
		if e.visible && gesture > e.consumedGesture {
			e.activeGesture = gesture
		} else {
			e.activeGesture = 0
		}
		ran := e.dispatch("event", arg)
		e.activeGesture = 0
		return ran
	}
	now := e.now()
	js, main := e.budget.decide(kind, now), e.mainBudget.decide(kind, now)
	if !js.run || !main.run {
		if e.budget.shouldKill(now) {
			e.kill(fmt.Sprintf("CPU quota: throttled for %.1f s (%d ms per %d ms, cpuKillAfterMs=%d)", e.budget.throttledFor(now)/1000,
				e.cfg.CPUQuota.Milliseconds(), e.cfg.CPUQuotaWindow.Milliseconds(), e.cfg.CPUKillAfter.Milliseconds()))
			return true
		}
		e.deferTask(kind, arg)
		e.stats.ThrottledTasks++
		e.throttledSinceDiag[kind]++
		if now-e.lastThrottleDiag >= 1000 {
			e.lastThrottleDiag = now
			kinds := make([]string, 0, len(e.throttledSinceDiag))
			for k := range e.throttledSinceDiag {
				kinds = append(kinds, k)
			}
			sort.Strings(kinds)
			var parts []string
			for _, k := range kinds {
				n := e.throttledSinceDiag[k]
				s := strconv.Itoa(n) + " " + k
				if n != 1 {
					s += "s"
				}
				parts = append(parts, s)
			}
			clear(e.throttledSinceDiag)
			window := fmt.Sprintf("%d ms of the %d ms per %d ms budget used", int(e.budget.used(now)), e.cfg.CPUQuota.Milliseconds(), e.cfg.CPUQuotaWindow.Milliseconds())
			if js.run {
				window = fmt.Sprintf("%d ms of the %d ms per %d ms main-thread budget used by layout queries and ops", int(e.mainBudget.used(now)), e.cfg.MainThreadQuota.Milliseconds(), e.cfg.CPUQuotaWindow.Milliseconds())
			}
			e.d.Diag(e, "cpu-throttled", "deferred "+strings.Join(parts, ", ")+": "+window)
		}
		retry := 0.0
		if !js.run {
			retry = js.retryAt
		}
		if !main.run {
			retry = max(retry, main.retryAt)
		}
		e.scheduleWake(retry)
		return false
	}
	e.task(kind, js.sliceMs, func() { e.callTw(kind, arg) })
	return true
}

func (e *Engine) deferTask(kind, arg string) {
	switch kind {
	case "frame":
		for i := range e.deferred {
			if e.deferred[i].kind == "frame" {
				e.deferred[i].arg = arg
				return
			}
		}
	case "timer":
		// Intervals do not pile up the ticks they missed.
		for _, d := range e.deferred {
			if d.kind == "timer" && d.arg == arg {
				return
			}
		}
	}
	e.deferred = append(e.deferred, deferredTask{kind, arg})
}

func (e *Engine) scheduleWake(at float64) {
	if e.wakeTimer != nil && at >= e.wakeAt {
		return
	}
	e.cancel(e.wakeTimer)
	e.wakeAt = at
	e.wakeTimer = e.after(time.Duration(max(0, at-e.now())*float64(time.Millisecond)), e.wake)
}

// wake runs the deferred tasks in order, and stops at one deferred again.
func (e *Engine) wake() {
	e.wakeTimer = nil
	e.wakeAt = math.Inf(1)
	e.hiddenTickAt = 0
	items := e.deferred
	e.deferred = nil
	for i, d := range items {
		if e.dead {
			return
		}
		if !e.dispatch(d.kind, d.arg) {
			e.deferred = append(slices.Clone(items[i:]), e.deferred...)
			return
		}
	}
}

func (e *Engine) timerFired(id int) {
	delete(e.jsTimers, id)
	if !e.visible {
		e.deferTask("timer", strconv.Itoa(id))
		if e.hiddenTickAt == 0 {
			e.hiddenTickAt = e.now() + 1000
		}
		e.scheduleWake(e.hiddenTickAt)
		return
	}
	e.dispatch("timer", strconv.Itoa(id))
}

// ───── the one way out ─────

func (e *Engine) hostBinary(context.Context, []string) (quickjs.Value, error) {
	if e.lastBinary == nil {
		return quickjs.NullValue(), nil
	}
	data := e.lastBinary
	e.lastBinary = nil
	return quickjs.BytesValue(data), nil
}

func (e *Engine) hostFunc(_ context.Context, args []string) (quickjs.Value, error) {
	var kind, arg string
	if len(args) > 0 {
		kind = args[0]
	}
	if len(args) > 1 {
		arg = args[1]
	}
	return e.hostCall(kind, arg), nil
}

// truncate cuts s to at most n bytes, at a character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// strtol reads an integer as C's strtol does: white space, a sign, digits;
// whole is whether nothing follows. An integer out of range is not one.
func strtol(s string) (n int64, whole, ok bool) {
	i := 0
	for i < len(s) && strings.IndexByte(" \t\n\v\f\r", s[i]) >= 0 {
		i++
	}
	start := i
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := i
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	if i == digits {
		return 0, s == "", s == "" // strtol of "" is 0, ending at once
	}
	n, err := strconv.ParseInt(s[start:i], 10, 64)
	return n, i == len(s), err == nil
}

// splitPrefix is s at its first colon: "error:text" is error and text.
func splitPrefix(s string) (string, string) {
	k, v, _ := strings.Cut(s, ":")
	return k, v
}

// countOps counts "op": in a batch: the key cannot be inside a JSON string,
// where a quote is always \".
func countOps(json string) int { return strings.Count(json, `"op":`) }

// countCanvasCommands counts the elements of each "cmds":[…] array of a
// batch, skipping the strings inside.
func countCanvasCommands(json string) int {
	const key = `"cmds":[`
	count := 0
	for pos := strings.Index(json, key); pos >= 0; {
		i := pos + len(key)
		depth, any := 1, false
		for ; i < len(json) && depth > 0; i++ {
			switch c := json[i]; c {
			case '"':
				for i++; i < len(json) && json[i] != '"'; i++ {
					if json[i] == '\\' {
						i++
					}
				}
				any = true
			case '[', '{':
				any = true
				depth++
			case ']', '}':
				depth--
			case ',':
				if depth == 1 {
					count++
				}
			case ' ', '\n', '\r', '\t':
			default:
				any = true
			}
		}
		if any {
			count++ // n elements are n − 1 commas
		}
		if i >= len(json) {
			break
		}
		next := strings.Index(json[i:], key)
		if next < 0 {
			break
		}
		pos = i + next
	}
	return count
}

func answerEvent(id int64) value {
	ev := object()
	ev.set("type", str("answer")).set("id", num(float64(id)))
	return ev
}

func (e *Engine) hostCall(kind, arg string) quickjs.Value {
	// Stopped by the host from inside this task: nothing more reaches it.
	if e.dead {
		return quickjs.Value{}
	}
	switch kind {
	case "ops":
		ops := countOps(arg)
		e.stats.Ops += ops
		// What the batch costs the host's main thread, charged to its window.
		e.taskOpsCostMs += opsCostMs(float64(ops), float64(countCanvasCommands(arg)))
		started := time.Now()
		reason := e.d.Ops(e, arg)
		e.hostTook(time.Since(started))
		if reason != "" {
			e.stop(reason)
		}
	case "query":
		return quickjs.StringValue(e.syncQuery(arg))
	case "now":
		return quickjs.NumberValue(coarse(e.now()))
	case "timer":
		e.setTimer(arg)
	case "clearTimer":
		if id, whole, ok := strtol(arg); whole && ok {
			if s, found := e.jsTimers[int(id)]; found && int64(int(id)) == id {
				e.cancel(s)
				delete(e.jsTimers, int(id))
			}
		}
	case "raf":
		if !e.visible {
			// One frame is asked for when the widget is seen again.
			e.frameWanted = true
		} else {
			e.d.RequestFrame(e)
		}
	case "log":
		level, text := splitPrefix(arg)
		e.d.Log(e, truncate(level, 64), truncate(text, 4000))
	case "diag":
		k, detail := splitPrefix(arg)
		e.d.Diag(e, truncate(k, 64), truncate(detail, 4000))
	case "listen":
		e.hostDelegate(func() { e.d.Listen(e, arg) })
	case "pd":
		e.hostDelegate(func() { e.d.PreventDefault(e, arg) })
	case "anim":
		e.hostDelegate(func() { e.d.Anim(e, arg) })
	case "bridge":
		e.bridge(arg)
	case "storage":
		e.storage(arg)
	case "intl":
		req, ok := parseJSON(arg, false)
		if !ok || !req.isObject() {
			return quickjs.StringValue("")
		}
		return quickjs.StringValue(e.intl.Format(arg))
	case "random":
		n, _, _ := strtol(arg)
		n = min(max(n, 0), 65536)
		b := make([]byte, n)
		rand.Read(b)
		var out strings.Builder
		out.Grow(int(n)*4 + 2)
		out.WriteByte('[')
		for i, x := range b {
			if i > 0 {
				out.WriteByte(',')
			}
			out.WriteString(strconv.Itoa(int(x)))
		}
		out.WriteByte(']')
		return quickjs.StringValue(out.String())
	case "stat":
		if s, ok := parseJSON(arg, false); ok && s.isObject() {
			e.stats.QueryCacheHits = s.get("cacheHits").intOr(0)
			e.stats.Missed = s.get("missed").intOr(0)
		}
	}
	return quickjs.Value{}
}

// hostDelegate is a call of the delegate whose time is not the script's:
// the validator's checks of listeners, keys and animations.
func (e *Engine) hostDelegate(f func()) {
	started := time.Now()
	f()
	e.hostTook(time.Since(started))
}

// hostTook takes d, which the host spent inside the script's call, off the
// script's time and its deadline.
func (e *Engine) hostTook(d time.Duration) {
	e.excluded += d
	e.deadline = e.deadline.Add(d)
	if e.js != nil {
		e.js.Extend(d)
	}
}

func (e *Engine) setTimer(arg string) {
	pair, ok := parseJSON(arg, false)
	if !ok || !pair.isArray() || pair.size() != 2 || !pair.at(0).isNumber() {
		return
	}
	id := pair.at(0).intOr(0)
	delay := pair.at(1).number() / 1000
	// NaN is no delay, as std::max(0.0, NaN) is 0.
	if !(delay > 0) {
		delay = 0
	}
	delay = min(delay, maxTimerDelaySeconds)
	// Hidden: 1 Hz, as a tab in the background; the timers keep the order
	// of their own delays.
	if !e.visible {
		delay = max(delay, 1+delay/10)
	}
	// An id that has a timer replaces it.
	if old, found := e.jsTimers[id]; found {
		e.cancel(old)
		delete(e.jsTimers, id)
	} else if len(e.jsTimers) >= e.cfg.MaxTimers {
		// The shim should have thrown a RangeError before asking: a shim's
		// bug, or a shim taken over.
		if !e.timerLimitReported {
			e.timerLimitReported = true
			e.d.Diag(e, "timer-limit-enforced", fmt.Sprintf("engine refused a timer beyond maxTimers=%d; the shim did not stop it", e.cfg.MaxTimers))
		}
		return
	}
	e.jsTimers[id] = e.after(time.Duration(delay*float64(time.Second)), func() {
		if !e.dead {
			e.timerFired(id)
		}
	})
}

// bridge is a call of TelegramWidget, checked in this order: the method and
// its arguments, the tap for the links and copyText, the haptics' limit;
// a request has a gate of its own. Lone surrogates stay WTF-8, for the
// checks to refuse.
func (e *Engine) bridge(arg string) {
	call, parsed := parseJSON(arg, true)
	method := call.at(0)
	name := "undefined"
	if parsed && call.isArray() && call.size() > 0 {
		if method.isString() {
			name = truncate(method.s, 64)
		} else {
			name = truncate(method.String(), 64)
		}
	}
	checked, ok := bridgeCall{}, false
	if parsed && call.isArray() {
		checked, ok = checkBridgeCall(method, call.at(1))
	}
	if !ok {
		if e.rejectedBridgeReported < maxRejectionReports {
			e.rejectedBridgeReported++
			e.d.Diag(e, "bridge-rejected", name+": unknown method or malformed arguments")
		}
		return
	}
	// A preview may only say it is ready and set its anchor.
	if e.cfg.Message.Preview && !allowedInPreview(name) {
		if e.previewBlockedReported < maxRejectionReports {
			e.previewBlockedReported++
			e.d.Diag(e, "preview-blocked", name+" ignored: a preview (an inline result not sent yet) takes no actions")
		}
		var id int64
		switch {
		case checked.request != nil:
			id = checked.request.id
		case checked.wallet != nil:
			id = checked.wallet.id
		default:
			return
		}
		ev := answerEvent(id)
		ev.set("error", str("NOT_ALLOWED")).set("reason", str("preview"))
		e.enqueue("bridge", ev.String())
		return
	}
	switch {
	case checked.resizeAnchor != nil:
		// Not an action: no tap, any visibility; the shim sends only changes.
		e.d.ResizeAnchor(e, *checked.resizeAnchor)
		return
	case checked.watchPublicData != nil:
		e.d.WatchPublicData(e, *checked.watchPublicData)
		return
	case checked.request != nil:
		e.request(checked.request.id, checked.request.data, checked.request.wallet)
		return
	case checked.wallet != nil:
		e.walletCall(checked.wallet.id, checked.wallet.call)
		return
	}
	if !e.cfg.Compat && isPrivilegedMethod(name) {
		if !(e.activeGesture > e.consumedGesture && e.visible) {
			if e.blockedBridgeReported < maxRejectionReports {
				e.blockedBridgeReported++
				e.d.Diag(e, "activation-blocked", name+" ignored: it needs a tap on the visible widget and runs in that tap's handler, one call per tap (called from the "+e.currentKind+" task)")
			}
			return
		}
		e.consumedGesture = e.activeGesture
		e.activeGesture = 0
	}
	if checked.copyText != nil {
		e.d.CopyText(e, *checked.copyText)
		return
	}
	a := *checked.action
	if a.Kind == ActionHaptic {
		switch e.haptics.decide(e.now(), e.visible) {
		case hapticReport:
			detail := "haptics of a hidden widget are dropped"
			if e.visible {
				detail = "haptics over 5 per burst or 10 per second, or outside a touch after a 1 s series, are dropped"
			}
			e.d.Diag(e, "haptic-limit", detail)
			return
		case hapticDrop:
			return
		}
	}
	e.d.Action(e, a)
}

// storage is the full areas a task changed, at most once a task after its
// ops. A preview's storage lives in this run only.
func (e *Engine) storage(arg string) {
	if e.cfg.Message.Preview {
		return
	}
	if len(arg) > maxStorageCommitBytes {
		e.rejectStorage(fmt.Sprintf("a commit of %d bytes cannot be within the quota", len(arg)))
		return
	}
	parsed, ok := parseJSON(arg, true)
	commit := storageCommit{}
	if ok {
		commit, ok = checkStorageCommit(parsed)
	}
	if !ok || !commit.hasLocal && !commit.hasSession {
		e.rejectStorage(fmt.Sprintf("a storage commit that is not { local?, session? } objects of strings within %d bytes each; the client keeps the previous content", storageQuotaBytes))
		return
	}
	if commit.hasLocal {
		e.d.Storage(e, "local", commit.local)
	}
	if commit.hasSession {
		e.d.Storage(e, "session", commit.session)
	}
}

func (e *Engine) rejectStorage(detail string) {
	if e.rejectedStorageReported < maxRejectionReports {
		e.rejectedStorageReported++
		e.d.Diag(e, "storage-rejected", detail)
	}
}

// ───── requests ─────

func refusalText(v requestVerdict) string {
	switch v {
	case verdictDisabled:
		return "the server allows no requests for this message (no can_query: a widget sent without allow_queries, or a forwarded copy of one sent without fwd_allow_queries)"
	case verdictBusy:
		return "a request is already in flight"
	case verdictNoActivation:
		return "it needs a tap on the visible widget, one request per tap; this message allows no background requests (no background_query)"
	case verdictRateLimited:
		return "background requests at most once per 5 s"
	case verdictNoWallet:
		return "the client has no wallet for this user"
	}
	return ""
}

func walletRefusalText(v requestVerdict) string {
	switch v {
	case verdictNoActivation:
		return "it needs a tap on the visible widget, or the answer to a call made by a tap within 10 s; one call each"
	case verdictBusy:
		return "a request or a wallet call is already in flight"
	}
	return refusalText(v)
}

// refusal reports request-blocked, at most 20 times, and is the bridge
// event that refuses request id.
func (e *Engine) refusal(id int64, code, reason, detail string) string {
	if e.blockedRequestsReported < maxRejectionReports {
		e.blockedRequestsReported++
		e.d.Diag(e, "request-blocked", detail)
	}
	ev := answerEvent(id)
	ev.set("error", str(code)).set("reason", str(reason))
	return ev.String()
}

// pressed is whether the task has a press no privileged call used yet.
func (e *Engine) pressed() bool {
	return e.cfg.Compat || e.activeGesture > e.consumedGesture && e.visible
}

func (e *Engine) usePress(v requestVerdict) {
	if v == verdictForeground && !e.cfg.Compat {
		e.consumedGesture = e.activeGesture
		e.activeGesture = 0
	}
}

func (e *Engine) request(id int64, data string, wallet bool) {
	m := e.cfg.Message
	v := e.requests.decide(e.now(), requestConditions{e.pressed(), e.visible, m.CanQuery, m.BackgroundQuery, wallet, m.Wallet})
	if code := v.refusal(); code != "" {
		why := refusalText(v)
		if wallet && v == verdictNoActivation {
			why = "a request for the wallet needs a tap on the visible widget, one request per tap"
		}
		e.enqueue("bridge", e.refusal(id, code, v.String(), "request refused ("+v.String()+"): "+why))
		return
	}
	e.usePress(v)
	// Off screen it waits for the widget to appear.
	if v == verdictHeld {
		e.heldRequest = &heldRequest{id, data}
		return
	}
	e.deliverRequest(id, data, wallet)
}

func (e *Engine) walletCall(id int64, call WalletCall) {
	m := e.cfg.Message
	v := e.requests.decideWallet(e.now(), e.pressed(), e.visible, m.CanQuery, m.Wallet)
	if code := v.refusal(); code != "" {
		e.enqueue("bridge", e.refusal(id, code, v.String(), "wallet."+call.Method+" refused ("+v.String()+"): "+walletRefusalText(v)))
		return
	}
	e.usePress(v)
	e.d.Wallet(e, call, e.responder(id, true))
}

func (e *Engine) deliverRequest(id int64, data string, wallet bool) {
	e.d.Request(e, Request{Data: data, Wallet: wallet}, e.responder(id, false))
}

// responder settles request id once, from any goroutine, back on the
// engine's.
func (e *Engine) responder(id int64, wallet bool) Responder {
	var once atomic.Bool
	return Responder{settle: func(o *Outcome) {
		if once.Swap(true) {
			return
		}
		var copied *Outcome
		if o != nil {
			c := *o
			copied = &c
		}
		e.post(func() { e.answer(id, copied, wallet) })
	}}
}

// answer is a request's outcome on the engine's goroutine: the gate frees,
// the answer is checked and goes into the widget.
func (e *Engine) answer(id int64, o *Outcome, wallet bool) {
	if e.dead {
		return
	}
	if o == nil {
		e.requests.finish(optTime{})
		detail := "request refused: the client handles no requests"
		if wallet {
			detail = "wallet call refused: the client handles no wallet calls"
		}
		e.input("bridge", e.refusal(id, "NOT_ALLOWED", "unsupported", detail))
		return
	}
	ev := answerEvent(id)
	switch a, ok := checkAnswer(o.Answer); {
	case o.Failure != Answered:
		e.requests.finish(optTime{})
		code := requestFailureCode(o.Failure)
		if wallet {
			code = walletFailureCode(o.Failure)
		}
		ev.set("error", str(code))
	case ok:
		e.requests.finish(someTime(e.now()))
		// Only the result: the bot changes its data with SetData.
		ev.set("result", orNull(a.Result))
	default:
		e.requests.finish(optTime{})
		e.d.Diag(e, "answer-rejected", fmt.Sprintf("the answer's result is not text of at most %d bytes (UTF-8, no NUL); the widget gets INVALID_ANSWER", maxRequestResultBytes))
		ev.set("error", str("INVALID_ANSWER"))
	}
	e.input("bridge", ev.String())
}

// syncQuery blocks the script until the host answers; the wait is not the
// script's time.
func (e *Engine) syncQuery(q string) string {
	if e.queryLimit != "" {
		return `{"error":"query budget exceeded"}`
	}
	started := time.Now()
	answer, binary := e.d.Query(e, q)
	took := time.Since(started)
	e.hostTook(took)
	e.stats.Queries++
	e.stats.QueryTime += took
	e.taskQueryMs += ms(took)
	e.taskQueries++
	if e.queryLimit = queryLimitHit(e.taskQueries, e.taskQueryMs); e.queryLimit != "" {
		// Every query was answered, but this task asked too many or held the
		// renderer too long: it is stopped at the next poll.
		e.js.Interrupt()
	}
	e.lastBinary = binary
	return answer
}

// ───── running the script ─────

func (e *Engine) kill(reason string) {
	if e.dead {
		return
	}
	e.dead = true
	e.heldRequest = nil
	e.pendingBeforeBoot = nil
	for _, s := range e.jsTimers {
		e.cancel(s)
	}
	clear(e.jsTimers)
	e.deferred = nil
	e.cancel(e.wakeTimer)
	e.wakeTimer = nil
	e.cancel(e.trailingStats)
	e.trailingStats = nil
	if e.js != nil {
		// What is running is interrupted at the next poll; the instance goes
		// with its call, and its memory with it.
		e.js.Close(e.ctx)
		e.live.Store(nil)
	}
	e.d.Died(e, reason)
}

// handleError is an exception or a limit of the script, at where.
func (e *Engine) handleError(err error, where string) {
	switch {
	case e.closing.Load():
		e.kill("terminated")
	case errors.Is(err, quickjs.ErrInterrupted) && e.queryLimit != "":
		e.kill(queryLimitReason(e.queryLimit, e.currentKind) + " (" + where + ")")
	case errors.Is(err, quickjs.ErrInterrupted):
		e.kill(fmt.Sprintf("CPU limit exceeded: more than %d ms of continuous execution (%s)", int(e.currentSliceMs), where))
	case errors.Is(err, quickjs.ErrOutOfMemory):
		e.kill(fmt.Sprintf("Memory limit exceeded (%d MB)", e.rt.limits.Heap>>20))
	case errors.Is(err, quickjs.ErrClosed):
		e.kill("terminated")
	case errors.Is(err, quickjs.ErrCrashed):
		e.kill("the engine failed (" + where + "): " + err.Error())
	default:
		text := err.Error()
		var thrown *quickjs.Error
		if errors.As(err, &thrown) {
			text = thrown.Message
		}
		if strings.Contains(strings.ToLower(text), "out of memory") {
			e.kill(fmt.Sprintf("Memory limit exceeded (%d MB)", e.rt.limits.Heap>>20))
			return
		}
		e.d.Log(e, "error", truncate("Uncaught "+text, 4000))
	}
}

// overdue is the task past its deadline: a script the engine's poll did not
// catch between calls.
func (e *Engine) overdue(where string) bool {
	if time.Now().After(e.deadline) {
		e.handleError(quickjs.ErrInterrupted, where)
		return true
	}
	return false
}

func (e *Engine) drainJobs() {
	for !e.dead {
		ran, err := e.js.RunJob(e.ctx)
		if err != nil {
			e.handleError(err, "promise job")
		}
		if !ran || e.dead || e.overdue("promise job") {
			return
		}
	}
}

// callTw calls the shim's dispatcher; its answer when it is a string.
func (e *Engine) callTw(kind, arg string) (string, bool) {
	if e.dead {
		return "", false
	}
	v, err := e.js.Call(e.ctx, "__twDispatch", kind, arg)
	if err != nil {
		e.handleError(err, kind)
		return "", false
	}
	return v.Text, v.Kind == quickjs.String
}

func (e *Engine) settle() {
	for i := 0; i < 20 && !e.dead; i++ {
		e.drainJobs()
		if e.dead {
			return
		}
		more, _ := e.callTw("endTick", "")
		if e.dead {
			return
		}
		if pending, err := e.js.JobPending(e.ctx); more != "1" && (err != nil || !pending) {
			return
		}
	}
}

// pumpScripts runs the widget's scripts the shim found, in order. Nothing is
// fetched and nothing is bundled: an external script never runs.
func (e *Engine) pumpScripts() {
	for i := 0; i < 1000 && !e.dead; i++ {
		next, ok := e.callTw("nextScript", "")
		if !ok || next == "" {
			return
		}
		s, ok := parseJSON(next, false)
		if !ok || !s.isObject() {
			return
		}
		id := s.get("id").intOr(0)
		ran := true
		e.resetDeadline()
		if src := s.find("src"); src != nil && src.isString() {
			ran = false
			e.d.Diag(e, "script-skipped", "external script not available: "+truncate(src.s, 200))
		} else if code := s.find("code"); code != nil && code.isString() {
			file := "inline-script-" + strconv.Itoa(id) + ".js"
			var err error
			if s.get("type").text() == "module" {
				_, err = e.js.EvalModule(e.ctx, file, code.s)
			} else {
				_, err = e.js.Eval(e.ctx, file, code.s)
			}
			if err != nil {
				e.handleError(err, file)
			}
		}
		if e.dead {
			return
		}
		e.settle()
		e.callTw("scriptDone", "["+strconv.Itoa(id)+","+strconv.FormatBool(ran)+"]")
		e.settle()
	}
}

// resetDeadline gives the script a slice from now. Telegram's clients
// measure the thread's CPU time with the wall clock as a backstop; here it
// is the wall clock, less what the host took.
func (e *Engine) resetDeadline() {
	e.deadline = time.Now().Add(time.Duration(e.currentSliceMs * float64(time.Millisecond)))
	e.js.SetDeadline(e.deadline)
	// Close's interrupt holds over the slice of the next script.
	if e.closing.Load() {
		e.js.Interrupt()
	}
}

// task runs one task of kind with a slice of sliceMs; its time goes to the
// quota, its queries and the cost of its ops to the main-thread window.
func (e *Engine) task(kind string, sliceMs float64, body func()) {
	if e.dead {
		return
	}
	// What was queued before Close runs no script.
	if e.closing.Load() {
		e.kill("terminated")
		return
	}
	e.currentKind = kind
	e.currentSliceMs = sliceMs
	e.excluded = 0
	e.taskQueryMs, e.taskQueries, e.taskOpsCostMs = 0, 0, 0
	e.queryLimit = ""
	started := time.Now()
	e.resetDeadline()
	body()
	if !e.dead {
		e.settle()
	}
	if !e.dead {
		e.pumpScripts()
	}
	// Past the limit but done before the interrupt landed: stopped all the same.
	if !e.dead && e.queryLimit != "" {
		e.kill(queryLimitReason(e.queryLimit, kind))
	}
	e.stats.Tasks++
	took := time.Since(started) - e.excluded
	e.stats.JSTime += took
	end := e.now()
	e.budget.record(ms(took), end)
	e.mainBudget.record(e.taskQueryMs+e.taskOpsCostMs, end)
	e.stats.Window = time.Duration(e.budget.used(end) * float64(time.Millisecond))
	if end-e.lastMemCheck > 1000 && !e.dead {
		e.lastMemCheck = end
		if n, err := e.js.Memory(e.ctx); err == nil {
			e.stats.Memory = n
		}
	}
	e.postStats(false)
}

// postStats reports at most once per 200 ms, the last state always.
func (e *Engine) postStats(force bool) {
	now := e.now()
	if force || now-e.lastStatsPost > 200 {
		e.lastStatsPost = now
		e.cancel(e.trailingStats)
		e.trailingStats = nil
		e.d.Stats(e, e.stats)
	} else if e.trailingStats == nil {
		e.trailingStats = e.after(200*time.Millisecond, func() {
			e.trailingStats = nil
			e.postStats(true)
		})
	}
}
