// SPDX-License-Identifier: Unlicense OR MIT

// Package appwindow runs the window shared by the applications of this
// project: it sets up the Material theme and the animation switch for every
// frame, watches the system color scheme and handles the window keys,
// leaving the content to the caller.
package appwindow

import (
	"image"
	"image/color"
	"komarugram/internal/alert"
	"komarugram/internal/crash"
	"komarugram/internal/diagnostics"
	"log"
	"maps"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"gio-mw/defaults"
	"gio-mw/exp/appearance"
	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/wdk/keynav"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/appicon"
	"komarugram/internal/motion"
	"komarugram/internal/pagevideo"
	"komarugram/internal/wallpaper"
)

// Content is what a window shows. It may also implement RecoverFrame() bool
// to leave or rebuild a failed view after its Update or Layout panics.
// Recovery runs after the frame's operations have been discarded; returning
// true schedules an immediate frame. See recoverContent.
//
// What is shown over another window (Host.Overlay) may implement
// Placed(image.Rectangle), told after each frame of the place the content has
// in the window, in pixels, empty while it is out of sight, for what lies over
// the drawing; and LayoutTitle(gtx, close), which draws the bar over the
// content in place of the title and the button that closes it.
type Content interface {
	// Theme returns the Material theme of the frame. It may create the theme
	// on its first call, which needs a frame context.
	Theme(gtx layout.Context) *token.Theme
	Update(gtx layout.Context)
	Layout(gtx layout.Context)
}

type Options struct {
	Title         string
	ProfileName   string // Empty excludes this window from opt-in profiling.
	Width, Height unit.Dp
	Locale        system.Locale
	// QuitOnEscape closes the window when Escape is released.
	QuitOnEscape bool
	TopMost      bool
	// PutAway has Back, and a touch beside the content, put a content over
	// another window away rather than close it: it waits, out of sight,
	// until it is raised.
	PutAway bool
	// DemoPanic raises one recoverable panic before the first UI update.
	DemoPanic bool
	// panicDialog marks the standalone crash window so its own failures do
	// not recursively open more crash windows.
	panicDialog bool
	// Transparent asks for a window the desktop shows through where the
	// content does not paint, and BlurBehind for the compositor to blur what
	// shows. Where either is unsupported the window is opaque or unblurred;
	// Window.Translucency reports what was granted.
	Transparent, BlurBehind bool
	// OwnFrame asks for the window's own frame in place of the system's,
	// where OwnFrameSupported.
	OwnFrame bool
}

// Spec describes one independent application window. Closed is called after
// its event loop has stopped and before the process considers the window gone.
type Spec struct {
	Options Options
	Build   func(w *Window) Content
	// Activated is called whenever this window gains keyboard focus.
	Activated func()
	Closed    func()
}

// Window is the running window as seen by its content.
type Window struct {
	*app.Window
	host *Host
	// Page is the window in the page of a browser, for the videos the page
	// plays under it.
	Page *pagevideo.Host
	// Motion decides whether widgets animate; the window applies it to
	// every frame.
	Motion *motion.Settings
	// Appearance follows the system color scheme; the window redraws when
	// it changes.
	Appearance *appearance.Monitor
	fullscreen bool
	// keys moves the keyboard over what the window shows, with the arrows.
	keys        keynav.Nav
	pendingSize app.Option
	profileName string
	titleMu     sync.Mutex
	title       string
	// titleDirty is whether the system has yet to get title.
	titleDirty bool
	suspended  atomic.Bool
	// transparent and blurred are what the platform granted of
	// Options.Transparent and Options.BlurBehind.
	transparent, blurred    bool
	frameDark, frameDarkSet bool
	frameColor              color.NRGBA
	// barsColor is the color the system's bars were given last (Android).
	barsColor color.NRGBA
	// iconMu has the last to set the icon set the newest.
	iconMu     sync.Mutex
	nativeIcon nativeWindowIcon
	// blurAsked is whether blur was asked for last; frame is the window's
	// own frame, drawn where the blur leaves it without the system's.
	blurAsked bool
	frame     frame
	// transparentAsked and blurWanted are the effects as they were asked
	// for last, and ownFrame whether the window draws its own frame because
	// the user would rather have it.
	transparentAsked, blurWanted, ownFrame bool
	// view is the native window, once there is one; captureExcluded is
	// whether it is hidden from screen capture, once captureApplied.
	view                            uintptr
	captureApplied, captureExcluded bool
	// caption is the height of the window's own frame over the content,
	// in pixels, as the last frame drew it.
	caption int
	// toldView and toldCaption are the native window and the caption last
	// told of to the content, which may host its own windows over the
	// content: it needs both, and neither has to change.
	toldView    uintptr
	toldCaption int
	// backdrop is the desktop the window draws behind its content, when it
	// blurs it by itself.
	backdrop backdrop
	// focused and minimized are what the system told of the window last, and
	// taken is whether the window was another content's before; see Replace.
	focused, minimized, taken bool
	turn                      turn
	// over are the contents over this one, and layer is this one's place
	// over another window, nil for a window of the system; see Host.Overlay.
	over  layers
	layer *layer
}

// Translucency reports whether the window is transparent and whether the
// compositor blurs behind it. It is meant for the window's own goroutine.
func (w *Window) Translucency() (transparent, blurred bool) {
	return w.transparent, w.blurred
}

// SetTranslucency sets what Translucency reports for a window that no
// system window shows, as in tests and renders, which draw it on their own:
// the window that has one learns it from the system, which overrides it.
func (w *Window) SetTranslucency(transparent, blurred bool) {
	w.transparent, w.blurred = transparent, blurred
}

// CanBeTransparent reports whether the window can be made transparent: it is
// now, or the system makes it when asked (macOS, where it is asked only when
// the surfaces are translucent, see WantsTransparent).
func (w *Window) CanBeTransparent() bool {
	return runtime.GOOS == "darwin" || w.transparent
}

// SetTitle changes the window title, from any goroutine. Setting the title
// it has does nothing: callers may repeat it on every update, and on
// Windows each change reconfigures the whole window.
//
// The window's own goroutine gives the title to the system, at its next
// event: an Option waits for the main thread, which, while it hands an
// event to another window, serves only that window's calls. A setting
// changed in one window, which tells every window's title, locked both
// windows so (the zoom of the article window, on macOS).
func (w *Window) SetTitle(title string) {
	w.titleMu.Lock()
	same := w.title == title
	w.title = title
	if !same {
		w.titleDirty = true
	}
	w.titleMu.Unlock()
	if !same && w.Window != nil {
		// Not w.Invalidate, which a suspended window ignores: the title
		// waits for its next event, which a hidden window may only have
		// once it is shown.
		w.Window.Invalidate()
	}
}

// applyTitle gives the system the title SetTitle was given last, if it has
// not had it. It runs on the window's goroutine.
func (w *Window) applyTitle() {
	w.titleMu.Lock()
	dirty, title := w.titleDirty, w.title
	w.titleDirty = false
	w.titleMu.Unlock()
	if dirty {
		setOption(w, app.Title(title))
	}
}

// setOption is w.Option, for the tests to see what is asked of the window.
var setOption = func(w *Window, opts ...app.Option) { w.Option(opts...) }

// PerformLater performs actions on w without waiting for them, from any
// goroutine; one window raising or closing another does so. Perform waits
// for the main thread, which, while it hands an event to the window
// calling, serves only that window: on macOS the two would wait for each
// other, as SetTitle's comment tells. The actions are not queued for w's
// own goroutine as the title is, since a minimized window may have no
// event to take them with, and a raise must reach it.
func (w *Window) PerformLater(actions system.Action) {
	go perform(w, actions)
}

// perform is w.Perform, for the tests to hold it.
var perform = func(w *Window, actions system.Action) { w.Perform(actions) }

// SetFrameDark picks the dark or the light look of the system's window frame
// (macOS), which otherwise follows the system, not the theme of the program.
// Setting the look it has does nothing.
func (w *Window) SetFrameDark(dark bool) {
	w.titleMu.Lock()
	same := w.frameDarkSet && w.frameDark == dark
	w.frameDarkSet, w.frameDark = true, dark
	w.titleMu.Unlock()
	if !same && w.Window != nil && runtime.GOOS == "darwin" {
		w.Option(app.DarkFrame(dark))
	}
}

// SetFrameColor colors the system's window frame (macOS), or its bars over
// and under the window (Android), as the content, so that the two match.
// Android picks dark or light icons for the bars by the color. Setting the
// color it has does nothing.
func (w *Window) SetFrameColor(c color.NRGBA) {
	w.titleMu.Lock()
	same := w.frameColor == c
	w.frameColor = c
	w.titleMu.Unlock()
	if !same && w.Window != nil && runtime.GOOS == "darwin" {
		w.Option(app.FrameColor(c))
	}
}

// colorBars gives the system's bars (Android) the frame's color, or the one
// of l, which is over the window. It runs in every frame, on the window's
// goroutine.
func (w *Window) colorBars(l *layer) {
	if runtime.GOOS != "android" || w.Window == nil {
		return
	}
	w.titleMu.Lock()
	c := w.frameColor
	w.titleMu.Unlock()
	if c = l.barsUnder(c); c != w.barsColor {
		w.barsColor = c
		w.Option(app.StatusColor(c), app.NavigationColor(c))
	}
}

// paintUnderBars fills the window, of size, with the frame's color, for the
// system's bars that insets leave room for: Android 15 and later ignore the
// color asked for them, and show what the window has there. The content is
// drawn over it, inside the insets.
func (w *Window) paintUnderBars(gtx layout.Context, size image.Point, insets app.Insets) {
	if insets == (app.Insets{}) {
		return
	}
	w.titleMu.Lock()
	c := w.frameColor
	w.titleMu.Unlock()
	corner := image.Pt(gtx.Dp(insets.Left), gtx.Dp(insets.Top))
	paint.FillShape(gtx.Ops, c, clip.Rect(image.Rectangle{Max: size}.Sub(corner)).Op())
}

// ResizeWindowed sets the client size on the window's own goroutine.
// When leaving maximized or fullscreen mode the OS restores its saved
// window bounds, which can overwrite a size applied in the same request.
// Wait for the windowed configuration before applying the new size.
func (w *Window) ResizeWindowed(width, height unit.Dp) {
	size := app.Size(width, height)
	if w.fullscreen || w.frame.maximized {
		w.pendingSize = size
		w.Option(app.Windowed.Option())
		return
	}
	w.Option(size)
}

// ToggleFullscreen switches between fullscreen and windowed mode. F11 does
// the same.
func (w *Window) ToggleFullscreen() {
	if w.fullscreen {
		w.Option(app.Windowed.Option())
	} else {
		w.Option(app.Fullscreen.Option())
	}
}

// Main opens the window, creates its content with build and runs it until
// the window is closed, then exits the process. It must be called from the
// main goroutine, like app.Main.
func Main(opts Options, build func(w *Window) Content) {
	MainMany([]Spec{{Options: opts, Build: build}})
}

// MainMany opens all windows in one process, each with its own event loop.
// Closing one window leaves the others running; the process exits after the
// last one closes. It must be called from the main goroutine.
func MainMany(specs []Spec) {
	if len(specs) == 0 {
		return
	}
	host := new(Host)
	host.EnableCrashDialogs()
	for _, spec := range specs {
		host.Open(spec)
	}
	host.Main()
}

// Host owns a dynamic group of windows in one process. Open may be called
// while Main is running, which lets one account window reopen another.
// The process exits once every window has closed and every Hold has been
// released.
type Host struct {
	// BeforeExit flushes process-scoped diagnostics after all windows close.
	BeforeExit func()
	// Overlay has a window opened while another is shown appear over that
	// one, inside it, where the system gives the application one window
	// (Android). It is set before the first window opens.
	Overlay bool
	// main is the window the others are shown over, with Overlay.
	main    *Window
	windows map[*Window]struct{}
	// icon is what appicon calls the windows' icon; see SetIcon.
	icon string
	// hidden are the windows minimized or not presented. When they are all
	// of them, release gives the memory they dropped back to the system.
	hidden  map[*Window]struct{}
	release *time.Timer
	// trims give the memory of closed windows back to the system.
	trims []*time.Timer
	// freed gives back the memory a view dropped; see ReleaseMemoryLater.
	freed *time.Timer
	mu    sync.Mutex
	// remaining counts the open windows and holds; held counts the holds.
	remaining, held int64
	started         bool
	failed          atomic.Bool
	crashOnce       sync.Once
	crashDialogs    map[string]bool
	ignoredPanics   map[string]bool
	// captureExcluded hides the windows from screen capture.
	captureExcluded atomic.Bool
	// theme is the Theme the user picked; see SetTheme.
	theme atomic.Int32
}

// Hold keeps the process running without a window, for work that goes on in
// the background, until release is called.
func (h *Host) Hold() (release func()) {
	h.mu.Lock()
	h.remaining++
	h.held++
	h.scheduleReleaseLocked()
	h.mu.Unlock()
	return sync.OnceFunc(func() {
		h.mu.Lock()
		h.held--
		h.scheduleReleaseLocked()
		h.mu.Unlock()
		h.done()
	})
}

// done ends a window or a hold, and the process with the last of them.
func (h *Host) done() {
	h.mu.Lock()
	h.remaining--
	last := h.started && h.remaining == 0
	h.mu.Unlock()
	if !last {
		return
	}
	if h.BeforeExit != nil {
		h.BeforeExit()
	}
	if h.failed.Load() {
		os.Exit(1)
	}
	os.Exit(0)
}

// ActivateAll raises every window with the XDG activation token, which may
// be empty; see [app.Window.Activate].
func (h *Host) ActivateAll(token string) {
	h.mu.Lock()
	windows := make([]*Window, 0, len(h.windows))
	for w := range h.windows {
		windows = append(windows, w)
	}
	h.mu.Unlock()
	for _, w := range windows {
		w.Activate(token)
	}
}

// releaseDelay lets the workers of hidden windows stop, and a window that
// is shown again at once skip the collection.
const releaseDelay = 5 * time.Second

// setHidden records whether w is hidden.
func (h *Host) setHidden(w *Window, hidden bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if hidden {
		if h.hidden == nil {
			h.hidden = map[*Window]struct{}{}
		}
		h.hidden[w] = struct{}{}
	} else {
		delete(h.hidden, w)
	}
	h.scheduleReleaseLocked()
}

// scheduleReleaseLocked starts the release when every window is hidden and
// cancels it otherwise. h.mu must be held.
func (h *Host) scheduleReleaseLocked() {
	if h.release != nil {
		h.release.Stop()
		h.release = nil
	}
	// Without windows, the process only waits in the background.
	if len(h.hidden) < len(h.windows) || len(h.windows) == 0 && h.held == 0 {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(releaseDelay, func() {
		h.mu.Lock()
		current := h.release == timer
		h.release = nil
		h.mu.Unlock()
		if current {
			allHidden()
			releaseMemory()
		}
	})
	h.release = timer
}

// ReleaseMemoryLater gives the system back, releaseDelay after the last
// call, memory that a view dropped in bulk, such as decoded sticker loops:
// the Go runtime returns it only gradually. A call in the meantime puts the
// release off, so that a view opened and closed again costs one collection.
func (w *Window) ReleaseMemoryLater() {
	if w.host != nil {
		w.host.releaseMemoryLater()
	}
}

// MemoryReleaser returns ReleaseMemoryLater bound to the process rather
// than to w, for what outlives the window, as a cache of the process does:
// w.ReleaseMemoryLater kept there held the window and its whole view after
// it closed.
func (w *Window) MemoryReleaser() func() {
	if w.host == nil {
		return func() {}
	}
	return w.host.releaseMemoryLater
}

// KeepMemory cancels the release ReleaseMemoryLater put off: the view that
// dropped the memory is shown again, and takes it back.
func (w *Window) KeepMemory() {
	if w.host == nil {
		return
	}
	h := w.host
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.freed != nil {
		h.freed.Stop()
		h.freed = nil
	}
}

func (h *Host) releaseMemoryLater() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.freed != nil {
		h.freed.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(releaseDelay, func() {
		h.mu.Lock()
		current := h.freed == timer
		if current {
			h.freed = nil
		}
		h.mu.Unlock()
		if current {
			releaseMemory()
		}
	})
	h.freed = timer
}

// closedReleaseDelays are when memory is released after a window closes:
// its UI's garbage in the Go heap, and what the GPU driver freed in the C
// heap, which glibc never returned. Without them every closed window left
// about 35 MB behind with Mesa. The second pass is for drivers that free
// later.
var closedReleaseDelays = []time.Duration{2 * time.Second, 10 * time.Second}

// releaseLaterLocked releases memory after the last window closed. h.mu must
// be held.
func (h *Host) releaseLaterLocked() {
	for _, t := range h.trims {
		t.Stop()
	}
	h.trims = h.trims[:0]
	for _, d := range closedReleaseDelays {
		h.trims = append(h.trims, time.AfterFunc(d, releaseMemory))
	}
}

// releaseMemory collects garbage and returns the freed pages to the system,
// which the Go runtime otherwise does only gradually and the C heap not at all.
// hiddenHooks are what OnAllHidden was given.
var hiddenHooks struct {
	mu sync.Mutex
	fs []func()
}

// OnAllHidden has f called whenever every window has been hidden or closed
// for releaseDelay, the process waiting in the background, before the
// memory is given back: for what serves only drawing, such as the processes
// that decode GIFs on the GPU. It runs on a goroutine of its own; a panic
// in it is reported and the others still run.
func OnAllHidden(f func()) {
	hiddenHooks.mu.Lock()
	defer hiddenHooks.mu.Unlock()
	hiddenHooks.fs = append(hiddenHooks.fs, f)
}

// allHidden calls what OnAllHidden was given.
func allHidden() {
	hiddenHooks.mu.Lock()
	fs := slices.Clone(hiddenHooks.fs)
	hiddenHooks.mu.Unlock()
	for _, f := range fs {
		crash.Guard("all windows hidden", f)
	}
}

func releaseMemory() {
	start := time.Now()
	// What a sync.Pool or a finalizer holds is freed by the second
	// collection, which FreeOSMemory makes.
	runtime.GC()
	debug.FreeOSMemory()
	trimCHeap()
	if r := diagnostics.Current(); r != nil {
		r.Event("process", "memory.released", "", time.Since(start), 0)
	}
}

// Open starts a window asynchronously, or with Overlay shows it over the one
// there is.
func (h *Host) Open(spec Spec) {
	h.mu.Lock()
	if main := h.main; main != nil {
		h.mu.Unlock()
		h.openOver(main, spec)
		return
	}
	h.remaining++
	w := &Window{Window: new(app.Window), host: h, title: spec.Options.Title}
	w.blurAsked = spec.Options.Transparent && spec.Options.BlurBehind
	w.transparentAsked, w.blurWanted, w.ownFrame = spec.Options.Transparent, spec.Options.BlurBehind, spec.Options.OwnFrame
	if h.windows == nil {
		h.windows = map[*Window]struct{}{}
	}
	h.windows[w] = struct{}{}
	if h.Overlay {
		h.main = w
	}
	h.mu.Unlock()
	go func() {
		opts := spec.Options
		w.Option(app.Title(opts.Title), app.Size(opts.Width, opts.Height))
		w.setIcon()
		w.Option(effectOptions(opts.Transparent, opts.BlurBehind, opts.OwnFrame)...)
		if opts.TopMost {
			w.Option(app.TopMost(true))
		}
		w.Page = pagevideo.NewHost()
		var err error
		for {
			var replaced bool
			replaced, err = runSafely(w, spec.Options, spec.Build, spec.Activated)
			if err != nil {
				log.Println(err)
				h.failed.Store(true)
			}
			if spec.Closed != nil {
				spec.Closed()
			}
			if !replaced {
				break
			}
			w, spec = h.succeed(w)
		}
		w.Page.Close()
		opts = spec.Options
		// A panic has its own dialog. What else ends a window is the system
		// refusing it, a GPU context mostly, and another window would fail
		// the same way: the system's message box tells it, before the
		// process ends with its last window.
		if _, panicked := err.(*crash.Panic); err != nil && !panicked {
			l := texts()
			alert.Error(l.T("window.error_title"), l.Format("window.failed", map[string]string{"title": opts.Title, "error": err.Error()}))
		}
		h.mu.Lock()
		h.releaseLaterLocked()
		delete(h.windows, w)
		delete(h.hidden, w)
		if h.main == w {
			h.main = nil
		}
		// The windows left may all be hidden.
		h.scheduleReleaseLocked()
		h.mu.Unlock()
		h.done()
	}()
}

func runSafely(w *Window, opts Options, build func(*Window) Content, activated func()) (replaced bool, err error) {
	where := "window " + opts.Title
	if opts.panicDialog {
		where = panicDialogWhere
	}
	defer crash.Recover(where, func(p *crash.Panic) { replaced, err = false, p })
	return run(w, opts, build, activated)
}

// Main enters Gio's process event loop. At least one window must be opened
// first, and Main must be called from the main goroutine.
func (h *Host) Main() {
	h.EnableCrashDialogs()
	h.mu.Lock()
	if h.remaining == 0 {
		h.mu.Unlock()
		return
	}
	h.started = true
	h.mu.Unlock()
	app.Main()
}

// EnableCrashDialogs subscribes before the first frame, including when Open
// starts a window goroutine before Main enters the process event loop.
func (h *Host) EnableCrashDialogs() {
	h.crashOnce.Do(func() { crash.Subscribe(h.showPanic) })
}

// run shows the content in w until the window is closed, or reports that
// another content is to take its place.
func run(w *Window, opts Options, build func(w *Window) Content, activated func()) (replaced bool, err error) {
	w.profileName = opts.ProfileName
	w.Motion = motion.New(w.Invalidate)
	defer w.Motion.Close()
	w.Appearance = appearance.Start(func(appearance.Scheme) { w.Invalidate() })
	defer w.Appearance.Close()
	defer defaults.SubscribeFonts(w.Invalidate)()
	content := build(w)
	if closer, ok := content.(interface{ Close() }); ok {
		defer closer.Close()
	}
	defer w.closeLayers()
	defer w.setDesktopView(wallpaper.View{})

	var ops op.Ops
	var fallback panicScreen
	demoPanicked := false
	where := "window " + opts.Title
	if opts.panicDialog {
		where = panicDialogWhere
	}
	// tell passes what happened to the window on to the content. A panic
	// there is reported, as one in a frame, and the window goes on: these
	// calls run outside a frame, where a panic would end the window.
	tell := func(fn func()) { crash.Guard(where, fn) }
	// theme is the content's theme of the last frame that had one, for
	// the window's frame around a panic, without asking the content again.
	var theme *token.Theme
	// tellFocus tells the content whether it has the keyboard: not while
	// another is over it.
	focused := false
	tellFocus := func(covered bool) {
		has := w.focused && !covered
		if observer, ok := content.(interface{ SetFocused(bool) }); ok && has != focused {
			tell(func() { observer.SetFocused(has) })
		}
		focused = has
	}
	if w.taken {
		// The system told the content before this one of the window, and
		// does not tell it again.
		if observer, ok := content.(interface{ SetMinimized(bool) }); ok && w.minimized {
			tell(func() { observer.SetMinimized(true) })
		}
		if observer, ok := content.(interface{ SetSuspended(bool) }); ok && w.suspended.Load() {
			tell(func() { observer.SetSuspended(true) })
		}
		if w.focused && activated != nil {
			tell(activated)
		}
		tellFocus(false)
		w.Window.Invalidate()
	}
	for {
		if w.Replaced() {
			return true, nil
		}
		ev := w.Event()
		w.applyTitle()
		if handle, ok := viewHandle(ev); ok {
			w.view, w.captureApplied = handle, false
			w.guardViewClose()
		}
		w.Page.Attach(ev)
		if view, ok := desktopView(ev); ok {
			w.setDesktopView(view)
			w.setNativeIconView(view.Window)
		}
		w.tellNativeView(content, tell)
		w.desktopEvent(ev)
		switch e := ev.(type) {
		case app.DestroyEvent:
			return false, e.Err
		case app.ConfigEvent:
			wasFullscreen := w.fullscreen
			w.fullscreen = e.Config.Mode == app.Fullscreen
			w.transparent, w.blurred = e.Config.Transparent, e.Config.BlurBehind
			w.frame.configure(e.Config)
			if w.pendingSize != nil {
				switch {
				case e.Config.Mode == app.Windowed:
					size := w.pendingSize
					w.pendingSize = nil
					w.Option(size)
				case wasFullscreen && e.Config.Mode == app.Maximized:
					// Leaving fullscreen can restore a previously maximized
					// window. Finish unmaximizing before applying the size.
					w.Option(app.Windowed.Option())
				}
			}
			w.backdrop.glass = glassState(e.Config)
			if ownsFrame() && w.blurAsked && !e.Config.Decorated && !e.Config.BlurBehind {
				// No blur was granted: the system's frame is the better
				// one, unless the user would rather have the window's.
				w.blurAsked = false
				if !w.ownFrame {
					w.Option(app.Decorated(true))
				}
			}
			hidden := e.Config.Suspended || e.Config.Mode == app.Minimized
			w.minimized = hidden
			if observer, ok := content.(interface{ SetMinimized(bool) }); ok {
				tell(func() { observer.SetMinimized(hidden) })
			}
			if w.suspended.Swap(hidden) != hidden {
				if observer, ok := content.(interface{ SetSuspended(bool) }); ok {
					tell(func() { observer.SetSuspended(hidden) })
				}
				w.tellLayers(func(c Content) {
					if observer, ok := c.(interface{ SetSuspended(bool) }); ok {
						observer.SetSuspended(hidden)
					}
				})
				if hidden {
					// Reset keeps the buffers of the last frame; a hidden
					// window gives them back.
					ops = op.Ops{}
					// The content may let go of its theme, whose fonts
					// are most of what it keeps.
					theme = nil
				}
				w.host.setHidden(w, hidden)
				if r := diagnostics.Current(); r != nil && opts.ProfileName != "" {
					name := "window.resumed"
					if hidden {
						name = "window.suspended"
					}
					r.Event(opts.ProfileName, name, "", 0, 0)
				}
				if !hidden {
					w.Invalidate()
				}
			}
			if e.Config.Focused && !w.focused && activated != nil {
				tell(activated)
			}
			w.focused = e.Config.Focused
			tellFocus(w.covered())
		case app.DropEvent:
			// Files dragged from other programs, where the content is.
			if target, ok := content.(interface{ Drop(app.DropEvent) }); ok {
				e.Position.Y -= float32(w.caption)
				tell(func() { target.Drop(e) })
				w.Invalidate()
			}
		case app.FrameEvent:
			if w.suspended.Load() {
				// Drain an already queued frame without running the UI or requesting more.
				ops.Reset()
				e.Frame(&ops)
				w.Page.End()
				if r := diagnostics.Current(); r != nil && opts.ProfileName != "" {
					r.Count(opts.ProfileName, "window.frame-skipped")
				}
				continue
			}
			var trace *diagnostics.Trace
			var frame diagnostics.Frame
			r := diagnostics.Current()
			if r != nil && opts.ProfileName != "" {
				frame.At = time.Now()
				frame.Window = opts.ProfileName
			}
			w.applyCapture()
			// What is over the window takes its input: it is drawn first,
			// and what is under it as it stands.
			over := w.topLayer()
			var overlay op.CallOp
			if over != nil {
				overlay = w.layoutLayer(app.NewContext(&w.over.ops, e), over, e.Size, e.Insets)
			}
			w.tellPlaces(over)
			tellFocus(over != nil)
			gtx := app.NewContext(&ops, e)
			if over != nil {
				gtx = gtx.Disabled()
			}
			gtx.Values = make(map[string]any)
			pagevideo.With(gtx, w.Page)
			if !frame.At.IsZero() {
				trace = diagnostics.NewTrace(r, opts.ProfileName, gtx.Values)
				frame.Width, frame.Height = gtx.Constraints.Max.X, gtx.Constraints.Max.Y
				frame.PxPerDp, frame.PxPerSp = gtx.Metric.PxPerDp, gtx.Metric.PxPerSp
			}
			w.titleMu.Lock()
			title := w.title
			w.titleMu.Unlock()
			window := gtx.Constraints.Max
			// All of the frame is guarded, the window's own keys and frame
			// too: they draw with the content's theme and title, and a
			// panic outside the guard would end the window.
			quit := false
			var area clip.Stack
			var below op.TransformStack
			var phase time.Time
			if p := crash.Guard(where, func() {
				gtx.Locale = opts.Locale
				if provider, ok := content.(interface{ Locale() system.Locale }); ok {
					gtx.Locale = provider.Locale()
				}
				theme = content.Theme(gtx)
				wdk.InitMaterialThemeInContext(gtx, theme)
				w.Motion.Frame(gtx)

				w.paintUnderBars(gtx, e.Size, e.Insets)
				area = clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
				event.Op(gtx.Ops, w.Window)
				w.layoutBackdrop(gtx, gtx.Constraints.Max)
				if quit = w.handleKeys(gtx, opts); quit {
					return
				}
				// The window's own frame takes the top of it, and the
				// content the rest.
				if actions := w.frame.layout(gtx, title, content); actions != 0 {
					w.Perform(actions)
				}
				caption := w.frame.height(gtx)
				w.caption = caption
				w.tellNativeView(content, tell)
				gtx.Constraints.Max.Y = max(gtx.Constraints.Max.Y-caption, 0)
				gtx.Constraints.Min.Y = min(gtx.Constraints.Min.Y, gtx.Constraints.Max.Y)
				below = op.Offset(image.Pt(0, caption)).Push(gtx.Ops)
				if trace != nil {
					phase = time.Now()
					frame.Setup = phase.Sub(frame.At)
				}
				if opts.DemoPanic && !demoPanicked {
					demoPanicked = true
					panic("demo panic (-demo-panic)")
				}
				// Around Update as well: a search field takes the arrows
				// there, which are for the rows under it.
				keynav.Layout(gtx, &w.keys, func(gtx layout.Context) {
					content.Update(gtx)
					if trace != nil {
						frame.Update = time.Since(phase)
						phase = time.Now()
					}
					content.Layout(gtx)
				})
			}); p != nil {
				// A panic leaves clip/transform stacks unbalanced and the frame
				// half recorded, so it is dropped as a whole.
				recovered := recoverContent(content)
				w.layoutPanic(&ops, e, theme, title, window, p, &fallback, recovered, overlay)
				w.colorBars(over)
				continue
			} else if quit {
				if runtime.GOOS == "js" {
					// Drain the close events so Gio removes the canvas and its listeners.
					ops.Reset()
					e.Frame(&ops)
					w.Perform(system.ActionClose)
					continue
				}
				return false, nil
			}
			if trace != nil {
				frame.Layout = time.Since(phase)
				phase = time.Now()
			}
			below.Pop()
			w.frame.layoutBorder(gtx, window)
			area.Pop()
			overlay.Add(gtx.Ops)
			w.colorBars(over)
			w.Page.Begin()
			e.Frame(gtx.Ops)
			w.Page.End()
			if trace != nil {
				frame.Submit = time.Since(phase)
				frame.Total = time.Since(frame.At)
				trace.Recorder.SetGPU(app.GPUInfo().String())
				trace.Finish(frame)
			}
		}
	}
}

// tellNativeView tells the content the native window and the height of the
// window's own frame over the content, once either changes, to what the
// content hosts over its own drawing: a web view of the news feed, say,
// needs the window to be embedded in and where the content begins. The
// view is the zero handle where the platform has none to give, and the
// content hosts nothing there.
func (w *Window) tellNativeView(content Content, tell func(fn func())) {
	if w.view == w.toldView && w.caption == w.toldCaption {
		return
	}
	w.toldView, w.toldCaption = w.view, w.caption
	observer, ok := content.(interface {
		SetNativeView(view uintptr, caption int)
	})
	if !ok {
		return
	}
	view, caption := w.view, w.caption
	tell(func() { observer.SetNativeView(view, caption) })
}

// layoutPanic draws the frame of a panic in place of the one dropped: the
// window's frame, with the theme of the last frame that had one, around
// the panic's text. The window's frame is drawn only when it does not
// panic in turn, and the text alone otherwise. With recovered, the content
// recovered, and is drawn again at once. What is over the window, overlay,
// stays there: it may be what tells of the panic.
func (w *Window) layoutPanic(ops *op.Ops, e app.FrameEvent, theme *token.Theme, title string, window image.Point, p *crash.Panic, fallback *panicScreen, recovered bool, overlay op.CallOp) {
	ops.Reset()
	gtx := app.NewContext(ops, e)
	gtx.Values = make(map[string]any)
	caption := 0
	framed := theme != nil && crash.Guard("window frame", func() {
		wdk.InitMaterialThemeInContext(gtx, theme)
		if actions := w.frame.layout(gtx, title, nil); actions != 0 {
			w.Perform(actions)
		}
		caption = w.frame.height(gtx)
	}) == nil
	if !framed {
		ops.Reset()
		gtx = app.NewContext(ops, e)
		gtx.Values = make(map[string]any)
		caption = 0
	}
	gtx.Constraints.Max.Y = max(gtx.Constraints.Max.Y-caption, 0)
	below := op.Offset(image.Pt(0, caption)).Push(gtx.Ops)
	fallback.layout(gtx, p)
	below.Pop()
	if framed {
		w.frame.layoutBorder(gtx, window)
	}
	if recovered {
		gtx.Execute(op.InvalidateCmd{})
	}
	overlay.Add(gtx.Ops)
	e.Frame(gtx.Ops)
	w.Page.End()
}

// handleKeys processes the window keys and reports whether to quit. It
// reads them before the content, and a key it reads the content never
// sees: Escape is the window's only when it closes the window, and the
// content's menus and dialogs take it otherwise.
func (w *Window) handleKeys(gtx layout.Context, opts Options) bool {
	filters := []event.Filter{key.Filter{Name: key.NameF11}}
	if opts.QuitOnEscape {
		filters = append(filters, key.Filter{Name: key.NameEscape})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return false
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Release {
			continue
		}
		switch e.Name {
		case key.NameEscape:
			if opts.QuitOnEscape {
				return true
			}
		case key.NameF11:
			w.ToggleFullscreen()
		}
	}
}

// Invalidate counts external redraw requests only while diagnostics is enabled.
func (w *Window) Invalidate() {
	if w.layer != nil {
		w.layer.parent.Invalidate()
		return
	}
	if w.suspended.Load() {
		if r := diagnostics.Current(); r != nil && w.profileName != "" {
			r.Count(w.profileName, "window.invalidate-suppressed")
		}
		return
	}
	if r := diagnostics.Current(); r != nil && w.profileName != "" {
		r.Count(w.profileName, "window.invalidate")
	}
	// A Window made without its app.Window, as in tests, has nothing to
	// redraw; work finishing in the background may still ask.
	if w.Window == nil {
		return
	}
	w.Window.Invalidate()
}

// CloseAll requests normal teardown so account workers and profile exports flush.
func (h *Host) CloseAll() {
	h.mu.Lock()
	windows := make([]*Window, 0, len(h.windows))
	for w := range h.windows {
		windows = append(windows, w)
	}
	h.mu.Unlock()
	for _, w := range windows {
		w.Perform(system.ActionClose)
		// On Wayland the close is only noted, and seen at the window's next
		// event: one that draws nothing had none until the pointer came.
		w.Window.Invalidate()
	}
}

// SetIcon gives the windows, those open and those to come, the icon that
// appicon calls name.
func (h *Host) SetIcon(name string) {
	h.mu.Lock()
	same := h.icon == name
	h.icon = name
	windows := slices.Collect(maps.Keys(h.windows))
	h.mu.Unlock()
	if same {
		return
	}
	for _, w := range windows {
		// It waits for the window, whose goroutine may be the caller's.
		go func() {
			defer crash.Recover("set the icon of a window", nil)
			w.setIcon()
			// Wayland shows it with the next frame.
			w.Window.Invalidate()
		}()
	}
}

// setIcon gives the window the host's icon.
func (w *Window) setIcon() {
	w.iconMu.Lock()
	defer w.iconMu.Unlock()
	w.applyIcon()
}

// windowIcon is the application's icon for a window, at the sizes desktops
// show it. Gio does not keep the images.
func (h *Host) windowIcon() app.Option {
	h.mu.Lock()
	name := h.icon
	h.mu.Unlock()
	images := appicon.ImagesOf(name, appicon.WindowSizes...)
	icons := make([]image.Image, len(images))
	for i, im := range images {
		icons[i] = im
	}
	return app.Icon(icons...)
}
