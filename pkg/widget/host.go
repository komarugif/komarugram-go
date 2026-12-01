// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Layout answers the layout queries of a widget's script, cleaned by the
// validator: a renderer's place. binary is the image data of getImageData.
// A Layout that is a Renderer as well is given what the widget makes, and
// answers from it.
type Layout interface {
	Answer(query string) (answer string, binary []byte)
}

// CannedLayout answers every layout query with the values of
// widget-sandbox's own harness (scripts/sandbox-node.ts, recording_host.h):
// every element a box of 100×20 at the origin, text 6 px a character, a
// viewport of 400×300. What is checked against it is the sandbox, the
// validator and the limits, not the layout.
type CannedLayout struct{}

// Answer answers q.
func (CannedLayout) Answer(query string) (string, []byte) {
	q, _ := parseJSON(query, false)
	switch q.get("q").text() {
	case "rect":
		return `{"x":0,"y":0,"width":100,"height":20,"top":0,"left":0,"right":100,"bottom":20}`, nil
	case "rects":
		return `[{"x":0,"y":0,"width":100,"height":20,"top":0,"left":0,"right":100,"bottom":20}]`, nil
	case "box":
		return `{"offsetWidth":100,"offsetHeight":20,"offsetTop":0,"offsetLeft":0,"offsetParent":0,"clientWidth":100,"clientHeight":20,"clientTop":0,"clientLeft":0,"scrollWidth":100,"scrollHeight":20,"scrollTop":0,"scrollLeft":0}`, nil
	case "cs":
		if q.get("prop").isString() {
			return `""`, nil
		}
		return `{"display":"block","width":"100px","height":"20px","font-size":"16px"}`, nil
	case "svg":
		switch m := q.get("method").text(); {
		case m == "getBBox":
			return `{"x":0,"y":0,"width":50,"height":12}`, nil
		case strings.Contains(m, "CTM"):
			return `{"a":1,"b":0,"c":0,"d":1,"e":0,"f":0}`, nil
		case m == "getPointAtLength":
			return `{"x":0,"y":0}`, nil
		}
		return "42", nil
	case "measureText":
		return `{"width":` + strconv.Itoa(len(q.get("text").text())*6) + `,"actualBoundingBoxAscent":8,"actualBoundingBoxDescent":2}`, nil
	case "matchMedia":
		return `{"matches":false}`, nil
	case "viewport":
		return `{"innerWidth":400,"innerHeight":300,"dpr":1}`, nil
	case "validity":
		return `{"valid":true,"message":""}`, nil
	case "elementFromPoint":
		return "0", nil
	case "canvasCall":
		if q.get("method").text() == "toDataURL" {
			return `"data:,"`, nil
		}
		return "false", nil
	case "imageData":
		return `{"width":0,"height":0}`, nil
	}
	return "null", nil
}

// Record is what a Host was given and did, in order.
type Record struct {
	// Ops are the validated batches, what a renderer would apply: JSON
	// arrays, those that came back empty left out.
	Ops []string
	// Raw are the batches as the script sent them, untrusted.
	Raw     []string
	Logs    []Log
	Diags   []Diag
	Queries []string
	// Listen, PreventDefault and Anims are the validated messages a
	// renderer would get.
	Listen, PreventDefault, Anims []string
	Actions                       []Action
	ResizeAnchors                 []string
	PublicDataWatches             []bool
	StorageCommits                []StorageCommit
	Requests                      []Request
	WalletCalls                   []WalletCall
	CopiedTexts                   []string
	FrameRequests                 int
	Nodes                         int
	Loaded                        bool
	// Height is the widget's as its Renderer last told it, within the
	// bubble's 50–600; 0 without a Renderer. Rendered is how many messages
	// the Renderer was sent.
	Height   float64
	Rendered int
	// Died is why the widget stopped, "" while it runs.
	Died  string
	Stats Stats
}

// Log is a line of the widget's console, or an uncaught exception ("error",
// "Uncaught …").
type Log struct{ Level, Text string }

// Diag is a diagnostic of the glue, the shim or the validator (whose kinds
// are prefixed "validator:").
type Diag struct{ Kind, Detail string }

// StorageCommit is an area of Web Storage the widget changed.
type StorageCommit struct {
	Area   string
	Values map[string]string
}

// HasDiag is whether a diagnostic of kind was made.
func (r *Record) HasDiag(kind string) bool {
	for _, d := range r.Diags {
		if d.Kind == kind {
			return true
		}
	}
	return false
}

// Host runs a widget as widget-sandbox's harness does: its Engine, its
// Validator, and a Layout for the script's queries, which lays the widget
// out when it is a Renderer. Every batch of the script goes through the
// validator, the widget stops when the validator says so, and the Record
// keeps what a renderer is given, the first thousand of each kind. For
// tests and tools: the client's own host will keep what it needs. Its
// callbacks run on the engine's goroutine.
type Host struct {
	engine    *Engine
	validator *Validator
	layout    Layout
	// renderer is layout when it is a Renderer; what follows is for it,
	// read and changed on the engine's goroutine (or before it runs).
	renderer Renderer
	cfg      Config
	qid      int
	viewport [3]float64
	compat   bool

	// OnRequest is the client's side of a request: respond now or later,
	// once. Nil handles none: the widget gets NOT_ALLOWED. Set it before
	// Start.
	OnRequest func(Request, Responder)
	// OnWallet is the same for a wallet call.
	OnWallet func(WalletCall, Responder)

	mu       sync.Mutex
	rec      Record
	changed  *sync.Cond
	gestures gestureCounter
	// rendererDead is a Renderer that failed: it is sent nothing more.
	rendererDead bool

	// hooks are the client's (SetHooks); lean keeps little of the record.
	hooks Hooks
	lean  bool
	// anchor is the resize anchor the widget set last.
	anchor string
}

// NewHost makes the host of a widget's HTML; layout nil is CannedLayout.
// Start boots it.
func (rt *Runtime) NewHost(ctx context.Context, html string, cfg Config, layout Layout) (*Host, error) {
	if layout == nil {
		layout = CannedLayout{}
	}
	h := &Host{layout: layout}
	h.renderer, _ = layout.(Renderer)
	h.changed = sync.NewCond(&h.mu)
	theme := "light"
	if cfg.Theme == "dark" {
		theme = "dark"
	}
	cfg.Theme = theme
	h.cfg, h.compat = cfg, cfg.Compat
	h.viewport = [3]float64{cfg.Width, cfg.Height, cfg.DPR}
	v, err := rt.NewValidator(ctx, theme, !cfg.Compat, func(kind, detail string) { h.diag("validator:"+kind, detail) })
	if err != nil {
		return nil, err
	}
	h.validator = v
	h.engine = rt.NewEngine(html, cfg, (*delegate)(h))
	return h, nil
}

// Engine is the host's engine, for its inputs.
func (h *Host) Engine() *Engine { return h.engine }

// Start boots the widget, once its Renderer, if it has one, has the theme,
// the safe area and the policy.
func (h *Host) Start() {
	h.startRenderer(h.cfg)
	h.engine.Start()
}

// Close stops the widget and lets it go, its validator after its engine.
func (h *Host) Close() {
	h.engine.Close()
	go func() {
		<-h.engine.Done()
		h.validator.Close()
	}()
}

// Record is a copy of what the host has recorded so far.
func (h *Host) Record() Record {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.rec
	r.Ops = append([]string(nil), r.Ops...)
	r.Raw = append([]string(nil), r.Raw...)
	r.Logs = append([]Log(nil), r.Logs...)
	r.Diags = append([]Diag(nil), r.Diags...)
	return r
}

// Wait waits until done says yes of the record, or timeout passes; false
// then. done is called with the host's lock held.
func (h *Host) Wait(timeout time.Duration, done func(*Record) bool) bool {
	expired := false
	t := time.AfterFunc(timeout, func() {
		h.mu.Lock()
		expired = true
		h.changed.Broadcast()
		h.mu.Unlock()
	})
	defer t.Stop()
	h.mu.Lock()
	defer h.mu.Unlock()
	for !done(&h.rec) {
		if expired {
			return false
		}
		h.changed.Wait()
	}
	return true
}

// WaitLoaded waits for the widget to load or die.
func (h *Host) WaitLoaded(timeout time.Duration) bool {
	return h.Wait(timeout, func(r *Record) bool { return r.Loaded || r.Died != "" })
}

func (h *Host) update(f func(*Record)) {
	h.mu.Lock()
	f(&h.rec)
	h.changed.Broadcast()
	h.mu.Unlock()
}

// maxRecorded is how much of each list a record keeps, the first ones: a
// widget can log, and send ops, for as long as it lives.
const maxRecorded = 1000

func appendBounded[T any](list []T, x T) []T {
	if len(list) >= maxRecorded {
		return list
	}
	return append(list, x)
}

func (h *Host) diag(kind, detail string) {
	h.update(func(r *Record) { r.Diags = keep(h, r.Diags, Diag{kind, detail}, false) })
}

// Input is an event of the renderer: trusted is input the renderer saw as
// real, a press of the user's. Every pointerdown begins a press, trusted or
// not.
func (h *Host) Input(event string, trusted bool) {
	ev, ok := parseJSON(event, false)
	if !ok || !ev.isObject() {
		return
	}
	h.mu.Lock()
	if ev.get("type").text() == "pointerdown" {
		h.gestures.pressBegan()
	}
	gesture := 0
	if trusted {
		gesture = h.gestures.gestureFor(ev)
	}
	h.mu.Unlock()
	if gesture > 0 {
		h.engine.ActivationEvent(ev.String(), gesture)
	} else {
		h.engine.Event(ev.String())
	}
}

// Press and Release are the renderer's primary press beginning and ending:
// a new gesture, and the haptics' window of a touch.
func (h *Host) Press() {
	h.mu.Lock()
	h.gestures.pressBegan()
	h.mu.Unlock()
	h.engine.PressBegan()
}

func (h *Host) Release() { h.engine.PressEnded() }

// SetTheme restyles the widget for the chat's theme.
func (h *Host) SetTheme(scheme string, params map[string]string) {
	if scheme != "dark" {
		scheme = "light"
	}
	h.engine.post(func() {
		h.render(h.engine, themeMessage(scheme, params, h.cfg.Tokens), 0)
		if ops := h.validator.SetTheme(scheme); ops != "[]" {
			h.update(func(r *Record) { r.Ops = keep(h, r.Ops, ops, true) })
			h.render(h.engine, `{"type":"ops","ops":`+ops+`}`, 0)
		}
		h.engine.Theme(scheme, params)
	})
}

// ───── Delegate ─────

// delegate is the host as its engine's Delegate, apart from its own API.
type delegate Host

func (d *delegate) Ops(e *Engine, ops string) string {
	h := (*Host)(d)
	clean, took := h.validator.ProcessOps(ops)
	e.chargeValidator(took)
	if reason := h.validator.Stopped(); reason != "" {
		h.update(func(r *Record) { r.Raw = keep(h, r.Raw, ops, true) })
		return reason
	}
	nodes := h.validator.NodeCount()
	h.update(func(r *Record) {
		r.Raw = keep(h, r.Raw, ops, true)
		if clean != "[]" {
			r.Ops = keep(h, r.Ops, clean, true)
		}
		r.Nodes = nodes
	})
	if clean != "[]" {
		h.render(e, `{"type":"ops","ops":`+clean+`}`, 0)
	}
	return ""
}

func (d *delegate) Query(e *Engine, q string) (string, []byte) {
	h := (*Host)(d)
	h.update(func(r *Record) { r.Queries = keep(h, r.Queries, q, true) })
	clean, ok, took := h.validator.ValidateQuery(q)
	e.chargeValidator(took)
	if !ok {
		return `{"error":"invalid query"}`, nil
	}
	parsed, ok := parseJSON(clean, false)
	if !ok {
		return `{"error":"invalid query"}`, nil
	}
	if parsed.get("q").text() == "matchMedia" && parsed.get("query").isString() {
		rewritten, took := h.validator.RewriteMediaQuery(parsed.get("query").s)
		e.chargeValidator(took)
		parsed.set("query", str(rewritten))
		clean = parsed.String()
	}
	if h.renderer == nil {
		return h.layout.Answer(clean)
	}
	h.qid++
	result, binary, ok := h.render(e, `{"type":"query","qid":`+strconv.Itoa(h.qid)+`,"query":`+clean+`}`, h.qid)
	if !ok {
		return `{"error":"dead"}`, nil
	}
	return result, binary
}

func (d *delegate) Listen(e *Engine, types string) {
	h := (*Host)(d)
	clean, took := h.validator.ValidateListen(types)
	e.chargeValidator(took)
	h.update(func(r *Record) { r.Listen = keep(h, r.Listen, clean, true) })
	h.render(e, `{"type":"listen","types":`+clean+`}`, 0)
}

func (d *delegate) PreventDefault(e *Engine, keys string) {
	h := (*Host)(d)
	clean, took := h.validator.ValidatePreventDefault(keys)
	e.chargeValidator(took)
	h.update(func(r *Record) { r.PreventDefault = keep(h, r.PreventDefault, clean, true) })
	h.render(e, `{"type":"preventDefault","keys":`+clean+`}`, 0)
}

func (d *delegate) Anim(e *Engine, anims string) {
	h := (*Host)(d)
	clean, took := h.validator.ValidateAnim(anims)
	e.chargeValidator(took)
	if clean != "[]" {
		h.update(func(r *Record) { r.Anims = keep(h, r.Anims, clean, true) })
		// now is the widget's clock: the renderer maps the animations' start
		// times onto its own by it.
		h.render(e, `{"type":"anim","now":`+jsonNumberText(e.now())+`,"anims":`+clean+`}`, 0)
	}
}

func (d *delegate) RequestFrame(*Engine) {
	h := (*Host)(d)
	h.update(func(r *Record) { r.FrameRequests++ })
	if f := h.hooks.Frame; f != nil {
		f()
	}
}

func (d *delegate) Log(_ *Engine, level, text string) {
	h := (*Host)(d)
	h.update(func(r *Record) { r.Logs = keep(h, r.Logs, Log{level, text}, false) })
}

func (d *delegate) Diag(_ *Engine, kind, detail string) {
	h := (*Host)(d)
	h.diag(kind, detail)
}

func (d *delegate) Action(_ *Engine, a Action) {
	h := (*Host)(d)
	h.update(func(r *Record) { r.Actions = keep(h, r.Actions, a, false) })
	if f := h.hooks.Action; f != nil {
		f(a)
	}
}

func (d *delegate) ResizeAnchor(_ *Engine, edge string) {
	h := (*Host)(d)
	h.update(func(r *Record) {
		r.ResizeAnchors = keep(h, r.ResizeAnchors, edge, false)
		h.anchor = edge
	})
	if f := h.hooks.Changed; f != nil {
		f()
	}
}

func (d *delegate) WatchPublicData(_ *Engine, on bool) {
	h := (*Host)(d)
	h.update(func(r *Record) { r.PublicDataWatches = keep(h, r.PublicDataWatches, on, false) })
}

func (d *delegate) Storage(_ *Engine, area string, values map[string]string) {
	h := (*Host)(d)
	h.update(func(r *Record) { r.StorageCommits = keep(h, r.StorageCommits, StorageCommit{area, values}, false) })
	if f := h.hooks.Storage; f != nil {
		f(area, values)
	}
}

func (d *delegate) Request(_ *Engine, req Request, respond Responder) {
	h := (*Host)(d)
	h.update(func(r *Record) { r.Requests = keep(h, r.Requests, req, false) })
	if h.OnRequest == nil {
		respond.Unsupported()
		return
	}
	h.OnRequest(req, respond)
}

func (d *delegate) Wallet(_ *Engine, c WalletCall, respond Responder) {
	h := (*Host)(d)
	h.update(func(r *Record) { r.WalletCalls = keep(h, r.WalletCalls, c, false) })
	if h.OnWallet == nil {
		respond.Unsupported()
		return
	}
	h.OnWallet(c, respond)
}

func (d *delegate) CopyText(_ *Engine, text string) {
	h := (*Host)(d)
	h.update(func(r *Record) { r.CopiedTexts = keep(h, r.CopiedTexts, text, false) })
	if f := h.hooks.CopyText; f != nil {
		f(text)
	}
}

func (d *delegate) Loaded(*Engine) {
	h := (*Host)(d)
	// After the loading tasks' ops: text changes are rate-limited from here on.
	h.validator.MarkLoaded()
	h.update(func(r *Record) { r.Loaded = true })
	if f := h.hooks.Changed; f != nil {
		f()
	}
}

func (d *delegate) Stats(_ *Engine, s Stats) {
	h := (*Host)(d)
	h.update(func(r *Record) { r.Stats = s })
}

func (d *delegate) Died(e *Engine, reason string) {
	h := (*Host)(d)
	h.update(func(r *Record) {
		if r.Died == "" {
			r.Died = reason
		}
	})
	if f := h.hooks.Changed; f != nil {
		defer f()
	}
	// The renderer keeps its last render, as a stopped widget's.
	if reason != "terminated" {
		label := h.cfg.StoppedLabel
		if label == "" || len(label) > maxToken {
			label = "Widget stopped"
		}
		msg := object()
		msg.set("type", str("frozen")).set("reason", str(label)).set("fatal", value{kind: jsonBool, b: true})
		h.render(e, msg.String(), 0)
	}
}

// gestureCounter numbers the presses of the user: every event of one
// physical press gets one number, and a press unlocks one privileged call.
type gestureCounter struct {
	number    int
	pressOpen bool
	lastType  string
}

// isUserActivation is a pointer's press or release, or a click with a
// click count: widgets get no keyboard, and the click Enter makes has none.
func isUserActivation(ev value) bool {
	if !ev.isObject() {
		return false
	}
	switch t := ev.get("type").text(); t {
	case "click", "dblclick":
		return ev.get("detail").number() > 0
	case "mousedown", "mouseup", "pointerdown", "pointerup":
		return true
	}
	return false
}

// pressBegan is the renderer's primary press: what follows is a new gesture.
func (g *gestureCounter) pressBegan() {
	g.pressOpen = false
	g.lastType = ""
}

// gestureFor is the gesture of a renderer's event, 0 when it is none.
func (g *gestureCounter) gestureFor(ev value) int {
	if !ev.isObject() {
		return 0
	}
	t := ev.get("type").text()
	continues := false
	switch t {
	case "mousedown":
		continues = g.lastType == "pointerdown"
	case "pointerup", "mouseup", "click":
		continues = g.pressOpen
	case "dblclick":
		continues = g.lastType == "click"
	case "pointerdown":
	default:
		return 0
	}
	if !continues && !isUserActivation(ev) {
		// A keyboard's click ends any chain.
		g.pressOpen = false
		g.lastType = ""
		return 0
	}
	if !continues {
		g.number++
	}
	g.pressOpen = t != "click" && t != "dblclick"
	g.lastType = t
	return g.number
}
