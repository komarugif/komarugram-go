// SPDX-License-Identifier: Unlicense OR MIT

// Package litehtml lays out and paints HTML widgets (docs/HTML_WIDGETS.md)
// with the renderer Telegram's own clients have: twidget
// (https://github.com/TelegramMessenger/twidget, at c42367b5, the commit
// Telegram Desktop pinned with widget-sandbox v0.6.5), TwidgetCore over
// twidget's fork of litehtml. Validated ops of widget-sandbox's protocol go
// in; layout answers, the widget's events, a display list and canvas
// batches come out.
//
// twidget (BSD 3-Clause, LICENSE.twidget), its litehtml (BSD 3-Clause,
// LICENSE.litehtml) and gumbo (Apache 2.0, LICENSE.gumbo) are compiled to
// WebAssembly (build/), embedded, and run by wazero in the sandbox of
// pkg/sandbox, which bounds their memory and their time. Each Renderer is
// an instance of its own, for one widget: its document, its fonts' and
// images' names, gone with Close. What the renderer needs of the platform,
// fonts, text widths, images and canvas bitmaps, it asks of a Backend.
//
// What the renderer reads, the ops, is made by a widget and passed by a
// validator that a widget may have taken over, so a renderer may be the
// widget's own as well. Nothing it answers is trusted here: every message,
// display list, canvas batch and composition is read as a stranger's,
// checked for its counts, coordinates, sizes and lengths, and its names of
// fonts, images and canvases held to those the Backend made. A renderer
// that answers what makes no sense, traps, or whose Backend panicked, is
// closed (ErrCrashed); the program goes on.
//
// A renderer is not interrupted: a call that took longer than Limits.Slow
// closes it after the fact (sandbox.ErrSlow), as for every module of the
// client. twidget charges a widget for its builds and stops one that
// takes too much (its render throttle) by itself.
package litehtml

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/pkg/sandbox"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

//go:embed litehtml.wasm.zst
var moduleZst []byte

// Limits bounds what a renderer may take.
type Limits struct {
	sandbox.Limits
	// Output bounds one answer of a renderer, in bytes: a display list, a
	// canvas batch, the messages of a call.
	Output int
}

// DefaultLimits give a renderer room for a widget of profile 1 with its
// canvases at their largest (2048² pixels together under the strict
// policy, 16 MB read back), and two seconds for a call, far over what a
// build takes. A renderer starts at about 3 MB.
var DefaultLimits = Limits{
	Limits: sandbox.Limits{Memory: 64 << 20, Slow: 2 * time.Second},
	Output: 32 << 20,
}

var (
	// ErrClosed is a call on a Renderer that was closed.
	ErrClosed = errors.New("litehtml: the renderer is closed")
	// ErrCrashed is a call that ended the renderer: a trap of the module, a
	// panic of the Backend, an answer that makes no sense. The Renderer is
	// closed, and every later call fails with it too.
	ErrCrashed = errors.New("litehtml: the renderer failed")
)

// FontMetrics are a font's, in CSS px.
type FontMetrics struct {
	// Ascent and Descent are from the baseline to the line box's top and
	// bottom, Height the line height the font asks for.
	Ascent, Descent, Height float32
	XHeight                 float32
	// ZeroWidth is the advance of "0", the `ch` unit.
	ZeroWidth float32
	// EmAscent and EmDescent are the em box a canvas places text on, adding
	// up to the size; zero when the font does not tell.
	EmAscent, EmDescent float32
}

// Backend is what the renderer needs of the platform (twidget's
// core/src/backend.h). Its methods are called from inside a Renderer's
// calls, on their goroutine, one at a time; what they are given has been
// bounded, and what they answer is the renderer's. A panic in one ends the
// Renderer (ErrCrashed).
type Backend interface {
	// CreateFont makes a font of families (CSS font-family, as written:
	// quotes kept, comma separated, generics resolved by the backend) and
	// features ("tnum=1,zero=1"; empty for the font's defaults), and answers
	// its handle, above 0, or 0 when no font could be made at all.
	CreateFont(families string, size float32, weight int, italic bool, features string) (int, FontMetrics)
	DeleteFont(font int)
	// TextWidth is the advance of text in font, in CSS px.
	TextWidth(font int, text string) float32
	// LoadImage decodes a data: URL (the renderer refuses any other) and
	// keeps it as id for the painter; ok is false when it is not an image.
	LoadImage(id int, url string) (w, h float32, ok bool)
	// CanvasRun draws ops on the w × h bitmap of canvas id, made on the
	// first batch; a CanvasReset makes it anew.
	CanvasRun(id, w, h int, ops []CanvasOp)
	// CanvasRead fills rgba, w × h × 4 bytes, with the straight RGBA of a
	// region of canvas id, transparent outside the bitmap, and reports
	// whether it has the canvas.
	CanvasRead(id, x, y, w, h int, rgba []byte) bool
	CanvasRelease(id int)
}

// The bounds of what the renderer asks of a Backend. Past them a font is
// not made, a text has no width, an image does not decode.
const (
	maxFamilies = 4 << 10
	maxFeatures = 1 << 10
	maxFontSize = 1 << 14
	maxTextRun  = 1 << 20
	maxImageURL = 8 << 20
)

// Runtime makes Renderers from the compiled module.
type Runtime struct {
	limits   Limits
	sandbox  *sandbox.Runtime
	compiled wazero.CompiledModule
}

type rendererKey struct{}

// NewRuntime compiles the renderer under limits.
func NewRuntime(ctx context.Context, limits Limits) (*Runtime, error) {
	if limits.Output <= 0 || limits.Output > math.MaxInt32 {
		return nil, errors.New("litehtml: limits out of range")
	}
	if limits.Memory < moduleMinimum {
		return nil, fmt.Errorf("litehtml: memory below the module's %d bytes", moduleMinimum)
	}
	sb, err := sandbox.NewRuntime(ctx, limits.Limits)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Runtime, error) {
		sb.Close(ctx)
		return nil, err
	}
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, sb.Wazero()); err != nil {
		return fail(fmt.Errorf("litehtml: wasi: %w", err))
	}
	if err := instantiateHost(ctx, sb.Wazero()); err != nil {
		return fail(fmt.Errorf("litehtml: host: %w", err))
	}
	compiled, err := sb.CompileZstdModule(ctx, moduleZst)
	if err != nil {
		return fail(err)
	}
	return &Runtime{limits: limits, sandbox: sb, compiled: compiled}, nil
}

// moduleMinimum is about what the module starts with: its stack of 2 MB
// (build/build.sh) and its data.
const moduleMinimum = 4 << 20

// Close lets the sandbox, every Renderer of it and the compiled module go.
func (rt *Runtime) Close(ctx context.Context) error { return rt.sandbox.Close(ctx) }

// Renderer is one widget's renderer. Its methods may be called from any
// goroutine; they run one at a time.
type Renderer struct {
	runtime *Runtime
	backend Backend

	// mu is held for the length of a call into the module.
	mu     sync.Mutex
	module api.Module
	// failed is why the Renderer answers no more: ErrClosed, or what
	// crashed it.
	failed error
	fn     functions
	// What the Backend has made, which the renderer's answers may name.
	fonts, images, canvases map[int]bool
	// hostTime is how long the call running has spent in the Backend.
	hostTime time.Duration
	// panicked is the panic of the Backend in the call running, and broken
	// what the module asked of it that made no sense.
	panicked *crash.Panic
	broken   error
}

type functions struct {
	in, out, receive, setWidth, setMaxHeight, setTheme, pointer, hover, wheel, key, editor, edit,
	endEditing, selectedText, clearSelection, selectableText, cursor, masterCSS, themeVariables,
	setResizeTracking, tick, wantsTick, nextTickIn, setCompositing, composition, clock, layerContent,
	imageReady, size, dirty, displayList, damage, trim, stats, html api.Function
}

// NewRenderer starts a renderer of a bubble width CSS px wide, at dpr
// device pixels to the CSS px, in the dark theme or the light, which asks
// backend for what it needs.
func (rt *Runtime) NewRenderer(ctx context.Context, backend Backend, width, dpr float64, dark bool) (*Renderer, error) {
	if backend == nil || !(width > 0 && width <= MaxCoord) || !(dpr > 0 && dpr <= 16) {
		return nil, errors.New("litehtml: a renderer out of range")
	}
	m, err := rt.sandbox.Instantiate(ctx, rt.compiled, wazero.NewModuleConfig().WithName("").
		WithStartFunctions("_initialize").WithSysNanotime().WithSysWalltime())
	if err != nil {
		return nil, err
	}
	r := &Renderer{runtime: rt, backend: backend, module: m, fonts: map[int]bool{}, images: map[int]bool{}, canvases: map[int]bool{}}
	for name, f := range map[string]*api.Function{
		"twl_in": &r.fn.in, "twl_out": &r.fn.out, "twl_receive": &r.fn.receive, "twl_set_width": &r.fn.setWidth,
		"twl_set_max_height": &r.fn.setMaxHeight, "twl_set_theme": &r.fn.setTheme, "twl_pointer": &r.fn.pointer,
		"twl_hover": &r.fn.hover, "twl_wheel": &r.fn.wheel, "twl_key": &r.fn.key, "twl_editor": &r.fn.editor,
		"twl_edit": &r.fn.edit, "twl_end_editing": &r.fn.endEditing, "twl_selected_text": &r.fn.selectedText,
		"twl_clear_selection": &r.fn.clearSelection, "twl_selectable_text": &r.fn.selectableText,
		"twl_cursor": &r.fn.cursor, "twl_master_css": &r.fn.masterCSS, "twl_theme_variables": &r.fn.themeVariables,
		"twl_set_resize_tracking": &r.fn.setResizeTracking, "twl_tick": &r.fn.tick, "twl_wants_tick": &r.fn.wantsTick,
		"twl_next_tick_in": &r.fn.nextTickIn, "twl_set_compositing": &r.fn.setCompositing,
		"twl_composition": &r.fn.composition, "twl_clock": &r.fn.clock, "twl_layer_content": &r.fn.layerContent,
		"twl_image_ready": &r.fn.imageReady, "twl_size": &r.fn.size, "twl_dirty": &r.fn.dirty,
		"twl_display_list": &r.fn.displayList, "twl_damage": &r.fn.damage, "twl_trim": &r.fn.trim,
		"twl_stats": &r.fn.stats, "twl_html": &r.fn.html,
	} {
		if *f = m.ExportedFunction(name); *f == nil {
			m.Close(ctx)
			return nil, fmt.Errorf("litehtml: no %s in the module", name)
		}
	}
	made := m.ExportedFunction("twl_create")
	if made == nil {
		m.Close(ctx)
		return nil, errors.New("litehtml: no twl_create in the module")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	res, err := r.call(ctx, made, api.EncodeF64(width), api.EncodeF64(dpr), flag(dark))
	if err != nil {
		return nil, err
	}
	if uint32(res) != 1 {
		r.close(ctx, ErrClosed)
		return nil, errors.New("litehtml: no renderer made")
	}
	return r, nil
}

func flag(b bool) uint64 {
	if b {
		return 1
	}
	return 0
}

// Close ends the renderer and frees its memory. It does not wait for a call
// that is running: the renderer is closed when that call ends.
func (r *Renderer) Close(ctx context.Context) error {
	if r.mu.TryLock() {
		defer r.mu.Unlock()
		return r.close(ctx, ErrClosed)
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		defer crash.Recover("litehtml: closing a renderer", nil)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.close(ctx, ErrClosed)
	}()
	return nil
}

// close ends the module, once; mu is held.
func (r *Renderer) close(ctx context.Context, why error) error {
	if r.failed != nil {
		return nil
	}
	r.failed = why
	return r.module.Close(ctx)
}

// crash closes a renderer that failed, and returns why. mu is held.
func (r *Renderer) crash(ctx context.Context, err error) error {
	r.close(ctx, fmt.Errorf("%w: %w", ErrCrashed, err))
	return r.failed
}

// call calls a function of the module, and ends the renderer on a trap, a
// panic of the Backend, what the module asked of it that made no sense, or
// a call that took past Limits.Slow. mu is held. An i32 of wazero's has
// garbage above it: the callers take the lower half.
func (r *Renderer) call(ctx context.Context, f api.Function, args ...uint64) (uint64, error) {
	if r.failed != nil {
		return 0, r.failed
	}
	r.hostTime, r.panicked, r.broken = 0, nil, nil
	started := time.Now()
	res, err := f.Call(context.WithValue(ctx, rendererKey{}, r), args...)
	if err != nil {
		return 0, r.crash(ctx, err)
	}
	if p := r.panicked; p != nil {
		r.panicked = nil
		return 0, r.crash(ctx, fmt.Errorf("the backend panicked: %v", p.Value))
	}
	if r.broken != nil {
		return 0, r.crash(ctx, r.broken)
	}
	// The time in the Backend is not the renderer's.
	if err := r.runtime.sandbox.Check(ctx, r.module, started.Add(r.hostTime)); err != nil {
		r.close(ctx, fmt.Errorf("%w: %w", ErrCrashed, err))
		return 0, r.failed
	}
	if len(res) > 1 {
		return 0, r.crash(ctx, errors.New("results of a call"))
	}
	if len(res) == 0 {
		return 0, nil
	}
	return res[0], nil
}

// text calls f, which answers with the length of a text at twl_out, and
// reads the text. mu is held.
func (r *Renderer) text(ctx context.Context, f api.Function, args ...uint64) ([]byte, error) {
	res, err := r.call(ctx, f, args...)
	if err != nil {
		return nil, err
	}
	return r.read(ctx, uint32(res))
}

// read reads the text of n bytes at twl_out. mu is held.
func (r *Renderer) read(ctx context.Context, n uint32) ([]byte, error) {
	if uint64(n) > uint64(r.runtime.limits.Output) {
		return nil, r.crash(ctx, fmt.Errorf("an answer of %d bytes", n))
	}
	at, err := r.call(ctx, r.fn.out)
	if err != nil {
		return nil, err
	}
	data, ok := r.module.Memory().Read(uint32(at), n)
	if !ok {
		return nil, r.crash(ctx, errors.New("an answer out of the module's memory"))
	}
	return append([]byte(nil), data...), nil
}

// messages calls f, which answers with renderer → host messages. mu is held.
func (r *Renderer) messages(ctx context.Context, f api.Function, args ...uint64) ([]Message, error) {
	data, err := r.text(ctx, f, args...)
	if err != nil {
		return nil, err
	}
	list, err := decodeMessages(data)
	if err != nil {
		return nil, r.crash(ctx, err)
	}
	return list, nil
}

// input has the module make room for what the next call reads, and writes
// parts into it one after another. mu is held.
func (r *Renderer) input(ctx context.Context, parts ...string) error {
	total := 0
	for _, p := range parts {
		total += len(p)
	}
	if total > r.runtime.limits.Output {
		return fmt.Errorf("litehtml: an input of %d bytes", total)
	}
	p, err := r.call(ctx, r.fn.in, uint64(total))
	if err != nil {
		return err
	}
	at := uint32(p)
	if total == 0 {
		return nil
	}
	if _, ok := r.module.Memory().Read(at, uint32(total)); at == 0 || !ok {
		// The module's memory is at its cap: the renderer is as it was.
		return fmt.Errorf("litehtml: no memory for an input of %d bytes", total)
	}
	for _, part := range parts {
		r.module.Memory().WriteString(at, part)
		at += uint32(len(part))
	}
	return nil
}

func (r *Renderer) font(id int) bool   { return id > 0 && r.fonts[id] }
func (r *Renderer) image(id int) bool  { return id > 0 && r.images[id] }
func (r *Renderer) canvas(id int) bool { return id > 0 && r.canvases[id] }

// Receive gives the renderer one host → renderer message of the protocol,
// as JSON: a batch of validated ops, a query, the theme, and the others of
// docs/protocol.md. It answers the renderer → host messages.
func (r *Renderer) Receive(ctx context.Context, msg []byte) ([]Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.input(ctx, string(msg)); err != nil {
		return nil, err
	}
	return r.messages(ctx, r.fn.receive, uint64(len(msg)))
}

// SetWidth gives the bubble's width in CSS px.
func (r *Renderer) SetWidth(ctx context.Context, width float64) ([]Message, error) {
	if !(width > 0 && width <= MaxCoord) {
		return nil, errors.New("litehtml: a width out of range")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.messages(ctx, r.fn.setWidth, api.EncodeF64(width))
}

// SetMaxHeight gives the tallest the widget may grow, in CSS px (600 until
// it is given): past it the document is cut off.
func (r *Renderer) SetMaxHeight(ctx context.Context, height float64) ([]Message, error) {
	if !(height > 0 && height <= MaxCoord) {
		return nil, errors.New("litehtml: a height out of range")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.messages(ctx, r.fn.setMaxHeight, api.EncodeF64(height))
}

// SetTheme gives the chat's colour scheme, which prefers-color-scheme in the
// document follows.
func (r *Renderer) SetTheme(ctx context.Context, dark bool) ([]Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.messages(ctx, r.fn.setTheme, flag(dark))
}

// PointerAction is what a pointer did.
type PointerAction int

// The pointer's actions.
const (
	PointerDown PointerAction = iota
	PointerMove
	PointerUp
	PointerCancel
)

// Modifiers are the keys held: bit 0 alt, 1 ctrl, 2 meta, 3 shift.
type Modifiers int

// The modifier keys.
const (
	Alt Modifiers = 1 << iota
	Ctrl
	Meta
	Shift
)

// Pointer is a finger, a pen or a mouse (Mouse) at x, y in CSS px of the
// widget. A mouse sends no touch events; button 2 is its secondary button.
func (r *Renderer) Pointer(ctx context.Context, action PointerAction, x, y float64, pointer int, primary, mouse bool, mods Modifiers, button int) ([]Message, error) {
	if action < PointerDown || action > PointerCancel || !finite(x, y) {
		return nil, errors.New("litehtml: a pointer out of range")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.messages(ctx, r.fn.pointer, uint64(action), api.EncodeF64(x), api.EncodeF64(y), uint64(uint32(int32(pointer))),
		flag(primary), flag(mouse), uint64(uint32(mods)), uint64(uint32(int32(button))))
}

// Hover is a mouse over the widget with no button down, at x, y; or, with
// leaving, gone from it.
func (r *Renderer) Hover(ctx context.Context, leaving bool, x, y float64, mods Modifiers) ([]Message, error) {
	if !finite(x, y) {
		return nil, errors.New("litehtml: a mouse out of range")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.messages(ctx, r.fn.hover, flag(leaving), api.EncodeF64(x), api.EncodeF64(y), uint64(uint32(mods)))
}

// Wheel is a wheel or a trackpad scrolling by dx, dy over x, y: in pixels
// (mode 0), lines (1) or pages (2).
func (r *Renderer) Wheel(ctx context.Context, x, y, dx, dy float64, mode int, mods Modifiers) ([]Message, error) {
	if !finite(x, y, dx, dy) || mode < 0 || mode > 2 {
		return nil, errors.New("litehtml: a wheel out of range")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.messages(ctx, r.fn.wheel, api.EncodeF64(x), api.EncodeF64(y), api.EncodeF64(dx), api.EncodeF64(dy),
		uint64(mode), uint64(uint32(mods)))
}

// Key is a keydown or a keyup (typ), with the DOM's key and code, for the
// control being edited, or the body.
func (r *Renderer) Key(ctx context.Context, typ, key, code string, repeat bool, mods Modifiers) ([]Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.input(ctx, typ, key, code); err != nil {
		return nil, err
	}
	return r.messages(ctx, r.fn.key, uint64(len(typ)), uint64(len(key)), uint64(len(code)), flag(repeat), uint64(uint32(mods)))
}

// Editor is the text control being edited, nil when none is.
func (r *Renderer) Editor(ctx context.Context) (*Editor, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := r.text(ctx, r.fn.editor)
	if err != nil {
		return nil, err
	}
	e, err := decodeEditor(data)
	if err != nil {
		return nil, r.crash(ctx, err)
	}
	return e, nil
}

// Edit gives the text of the control being edited, of generation, as the
// platform's editor changed it; inputType is the DOM's, insertText when empty.
func (r *Renderer) Edit(ctx context.Context, generation uint64, text, inputType string) ([]Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.input(ctx, text, inputType); err != nil {
		return nil, err
	}
	return r.messages(ctx, r.fn.edit, api.EncodeF64(float64(generation)), uint64(len(text)), uint64(len(inputType)))
}

// EndEditing tells that the platform's editor let go.
func (r *Renderer) EndEditing(ctx context.Context) ([]Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.messages(ctx, r.fn.endEditing)
}

// SelectedText is the text a mouse selected, empty without a selection.
func (r *Renderer) SelectedText(ctx context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := r.text(ctx, r.fn.selectedText)
	return string(data), err
}

// SelectableText is the text under user-select: text as laid out, in
// document order.
func (r *Renderer) SelectableText(ctx context.Context) ([]Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := r.text(ctx, r.fn.selectableText)
	if err != nil {
		return nil, err
	}
	runs, err := decodeRuns(data)
	if err != nil {
		return nil, r.crash(ctx, err)
	}
	return runs, nil
}

// ClearSelection drops the selection, and reports whether there was one.
func (r *Renderer) ClearSelection(ctx context.Context) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	res, err := r.call(ctx, r.fn.clearSelection)
	return uint32(res) != 0, err
}

// Cursor is the CSS cursor where the mouse last was: "auto" when the
// document says nothing, or what it says, if it is a word.
func (r *Renderer) Cursor(ctx context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := r.text(ctx, r.fn.cursor)
	if err != nil || !word(string(data)) || len(data) == 0 {
		return "auto", err
	}
	return string(data), nil
}

// MasterCSS is the style sheet documents are parsed with: litehtml's,
// twidget's, and the profile's UA layer with the theme's values in.
func (r *Renderer) MasterCSS(ctx context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := r.text(ctx, r.fn.masterCSS)
	return string(data), err
}

// HTML is the document as HTML, as the renderer serialised it last: for
// diagnostics.
func (r *Renderer) HTML(ctx context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := r.text(ctx, r.fn.html)
	return string(data), err
}

// ThemeVariables are the variables set on the document's root: the theme's,
// and the content safe area's.
func (r *Renderer) ThemeVariables(ctx context.Context) (map[string]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := r.text(ctx, r.fn.themeVariables)
	if err != nil {
		return nil, err
	}
	var vars map[string]string
	if err := json.Unmarshal(data, &vars); err != nil {
		return nil, r.crash(ctx, err)
	}
	return vars, nil
}

// SetResizeTracking has the renderer tell where content went when the
// document changes height (a "size" message's "resize"), preferring the
// bottom to keep still when the content does not decide.
func (r *Renderer) SetResizeTracking(ctx context.Context, on, prefersBottom bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.call(ctx, r.fn.setResizeTracking, flag(on), flag(prefersBottom))
	return err
}

// Tick is one display frame: animations advance, coalesced moves go out.
func (r *Renderer) Tick(ctx context.Context) ([]Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.messages(ctx, r.fn.tick)
}

// WantsTick reports whether something waits for the next frame.
func (r *Renderer) WantsTick(ctx context.Context) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	res, err := r.call(ctx, r.fn.wantsTick)
	return uint32(res) != 0, err
}

// NextTickIn is, when WantsTick is false, how long until a Tick is due
// anyway; ok is false when nothing is scheduled.
func (r *Renderer) NextTickIn(ctx context.Context) (d time.Duration, ok bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	res, err := r.call(ctx, r.fn.nextTickIn)
	if err != nil {
		return 0, false, err
	}
	s := api.DecodeF64(res)
	if !(s < 1e6) {
		return 0, false, nil
	}
	return time.Duration(max(s, 0) * float64(time.Second)), true, nil
}

// SetCompositing lets a platform's compositor run animations of transform
// and opacity (Composition); off by default.
func (r *Renderer) SetCompositing(ctx context.Context, on bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.call(ctx, r.fn.setCompositing, flag(on))
	return err
}

// Composition is the layers above the display list Paint returned last.
func (r *Renderer) Composition(ctx context.Context) (Composition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := r.text(ctx, r.fn.composition)
	if err != nil {
		return Composition{}, err
	}
	c, err := decodeComposition(data)
	if err != nil {
		return Composition{}, r.crash(ctx, err)
	}
	return c, nil
}

// LayerContent is layer index of the last Composition as a display list; ok
// is false past the last layer.
func (r *Renderer) LayerContent(ctx context.Context, index int) (list DisplayList, ok bool, err error) {
	if index < 0 || index > math.MaxInt32 {
		return nil, false, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	res, err := r.call(ctx, r.fn.layerContent, uint64(index))
	if err != nil || uint32(res) == math.MaxUint32 {
		return nil, false, err
	}
	data, err := r.read(ctx, uint32(res))
	if err != nil {
		return nil, false, err
	}
	if list, err = decodeDisplayList(data, r); err != nil {
		return nil, false, r.crash(ctx, err)
	}
	return list, true, nil
}

// Clock is the renderer's clock, in seconds: what a layer's track starts on.
func (r *Renderer) Clock(ctx context.Context) (float64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	res, err := r.call(ctx, r.fn.clock)
	if s := api.DecodeF64(res); err == nil && !(s >= 0 && s <= 1e10) {
		return 0, r.crash(ctx, fmt.Errorf("a clock at %v", s))
	}
	return api.DecodeF64(res), err
}

// ImageReady gives the size of image id for a Backend that decodes images
// after LoadImage answered: the document is built anew with it.
func (r *Renderer) ImageReady(ctx context.Context, id int, w, h float32) ([]Message, error) {
	if id <= 0 || id > math.MaxInt32 || !(w >= 0 && w <= MaxCoord && h >= 0 && h <= MaxCoord) {
		return nil, errors.New("litehtml: an image out of range")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.images[id] = true
	return r.messages(ctx, r.fn.imageReady, uint64(uint32(int32(id))), uint64(math.Float32bits(w)), uint64(math.Float32bits(h)))
}

// Size is the widget's width in CSS px and the height its document
// converged to.
func (r *Renderer) Size(ctx context.Context) (width, height int, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	res, err := r.call(ctx, r.fn.size)
	if err != nil {
		return 0, 0, err
	}
	width, height = int(uint32(res>>32)), int(uint32(res))
	if width > MaxCoord || height > MaxCoord {
		return 0, 0, r.crash(ctx, fmt.Errorf("a size of %d × %d", width, height))
	}
	return width, height, nil
}

// Dirty reports whether the document changed since it was painted last.
func (r *Renderer) Dirty(ctx context.Context) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	res, err := r.call(ctx, r.fn.dirty)
	return uint32(res) != 0, err
}

// Paint records the document into a display list.
func (r *Renderer) Paint(ctx context.Context) (DisplayList, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := r.text(ctx, r.fn.displayList)
	if err != nil {
		return nil, err
	}
	list, err := decodeDisplayList(data, r)
	if err != nil {
		return nil, r.crash(ctx, err)
	}
	return list, nil
}

// Damage is where the last Paint differs from the one before, in CSS px:
// all is true when everything must be painted.
func (r *Renderer) Damage(ctx context.Context) (rects []Rect, all bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := r.text(ctx, r.fn.damage)
	if err != nil {
		return nil, false, err
	}
	rects, all, err = decodeDamage(data)
	if err != nil {
		return nil, false, r.crash(ctx, err)
	}
	return rects, all, nil
}

// Trim drops the renderer's caches, for a widget off screen; the next Paint
// paints everything.
func (r *Renderer) Trim(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.call(ctx, r.fn.trim)
	return err
}

// Stats are the timings of the renderer's builds.
func (r *Renderer) Stats(ctx context.Context) (Stats, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := r.text(ctx, r.fn.stats)
	if err != nil {
		return Stats{}, err
	}
	var s Stats
	if err := json.Unmarshal(data, &s); err != nil {
		return Stats{}, r.crash(ctx, err)
	}
	return s, nil
}

// Memory is how much memory the renderer's instance holds, in bytes.
func (r *Renderer) Memory() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failed != nil {
		return 0
	}
	return int(r.module.Memory().Size())
}

func finite(v ...float64) bool {
	for _, x := range v {
		if !(math.Abs(x) <= MaxCoord) {
			return false
		}
	}
	return true
}

type wireEditor struct {
	Editor
	Frame []float32 `json:"frame"`
	Clip  []float32 `json:"clip"`
	Color uint32    `json:"color"`
}

func decodeEditor(data []byte) (*Editor, error) {
	var w *wireEditor
	if err := json.Unmarshal(data, &w); err != nil {
		return nil, fmt.Errorf("an editor: %w", err)
	}
	if w == nil {
		return nil, nil
	}
	e := w.Editor
	var err error
	if e.Frame, err = rect(w.Frame); err != nil {
		return nil, err
	}
	if w.Clip != nil {
		if e.Clip, err = rect(w.Clip); err != nil {
			return nil, err
		}
		e.HasClip = true
	}
	e.Color = argb(w.Color)
	if !(e.FontSize > 0 && e.FontSize <= maxFontSize) || len(e.Text) > maxTextRun || len(e.Placeholder) > maxTextRun ||
		len(e.FontFamily) > maxFamilies || !word(e.InputType) || e.Align < 0 || e.Align > 2 {
		return nil, errors.New("an editor out of range")
	}
	return &e, nil
}
