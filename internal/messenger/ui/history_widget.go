// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/litehtml"
	"komarugram/pkg/widget"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

// HTML widgets in the history (steps 5 and 6 of docs/HTML_WIDGETS.md): a
// widget's bubble shows the state its page draws, booted off the window's
// goroutine through pkg/widget (its script and the validator) and
// pkg/litehtml (the renderer), and painted by widgetPainter. A widget seen
// stays alive (history_widget_live.go): it takes the pointer, and runs its
// timers and frames. What paints a state is its display list and the fonts
// and pictures it names (widgetShot), a few hundred KB; the instances hold
// about 17 MB. A widget that cannot be alive (all the room taken by widgets
// on screen, or stopped too often) shows its first state, booted and let go
// as step 5 did. A row laid out again in another width, theme or text size
// boots its widget anew.

// widgetsKey keeps the switch of widgets in a frame's Values.
const widgetsKey = "komarugram/ui.widgets"

// withWidgets makes on the switch of widgets of the frame of gtx.
func withWidgets(gtx layout.Context, on bool) {
	if gtx.Values != nil {
		gtx.Values[widgetsKey] = on
	}
}

// widgetsOn tells whether the frame draws widgets: on where it does not say,
// as the settings' default is.
func widgetsOn(gtx layout.Context) bool {
	on, ok := gtx.Values[widgetsKey].(bool)
	return !ok || on
}

// widgetsLook is the switch of widgets as a part of the history's
// LookRevision: off, a widget's row is a line of text, and the heights kept
// of its rows are another environment's.
func widgetsLook(gtx layout.Context) uint32 {
	if widgetsOn(gtx) {
		return 0
	}
	return 0x77696467
}

// showsWidget tells whether m's bubble draws its widget: off in the
// settings, or of a payload that did not inflate, it is unsupported media.
func showsWidget(gtx layout.Context, m *model.Message) bool {
	return m.Widget != nil && m.Widget.HTML != "" && widgetsOn(gtx)
}

// The boot of a widget's first state.
const (
	// maxWidgetBoots bounds the widgets booting at once: each holds its
	// engine and validator (14.3 MB of the sandbox's budget of 256) and its
	// renderer (3.3 MB) until its first state is drawn, and a core.
	maxWidgetBoots = 2
	// widgetLoadTimeout is how long a widget may take to load: past it, what
	// it drew is its first state.
	widgetLoadTimeout = 5 * time.Second
	// widgetQuiet is how long the renderer must be sent nothing after the
	// load for the widget to have settled, and widgetSettle the longest it is
	// waited for: the timers a page sets at its load draw in that time.
	widgetQuiet  = 60 * time.Millisecond
	widgetSettle = 400 * time.Millisecond
	// widgetStopWait is how long a widget's engine is waited for to end
	// after it is closed: a hung one holds its goroutine, not the boot.
	widgetStopWait = 2 * time.Second
	// widgetPlaceholderHeight is the height of a widget of an auto height
	// before its first state, in dp, where none was kept.
	widgetPlaceholderHeight = 160
)

// widgetBootSlots are the boots that may run.
var widgetBootSlots = make(chan struct{}, maxWidgetBoots)

// widgetRuntimes are the engines and the renderer compiled, once a process,
// on the first widget's boot (about 3 s), and kept.
var widgetRuntimes struct {
	once      sync.Once
	widgets   *widget.Runtime
	renderers *litehtml.Runtime
	err       error
}

func widgetRuntime() (*widget.Runtime, *litehtml.Runtime, error) {
	widgetRuntimes.once.Do(func() {
		ctx := context.Background()
		w, err := widget.NewRuntime(ctx)
		if err != nil {
			widgetRuntimes.err = err
			return
		}
		r, err := litehtml.NewRuntime(ctx, litehtml.DefaultLimits)
		if err != nil {
			w.Close(ctx)
			widgetRuntimes.err = err
			return
		}
		widgetRuntimes.widgets, widgetRuntimes.renderers = w, r
	})
	if widgetRuntimes.widgets == nil && widgetRuntimes.err == nil {
		// A panic left them unmade.
		return nil, nil, errors.New("widgets: no runtime")
	}
	return widgetRuntimes.widgets, widgetRuntimes.renderers, widgetRuntimes.err
}

// widgetThemeKeys are the 15 keys of the palette a widget is told.
var widgetThemeKeys = [...]string{
	"bg_color", "text_color", "hint_color", "link_color", "button_color", "button_text_color",
	"secondary_bg_color", "accent_text_color", "subtitle_text_color", "destructive_text_color",
	"section_bg_color", "section_header_text_color", "section_separator_color", "header_bg_color", "bottom_bar_bg_color",
}

// widgetSpec is what a widget's first state is booted for. It is
// comparable: a row asks for the state of its spec, and a state of another
// is booted anew.
type widgetSpec struct {
	html string
	// width is the widget's in CSS px (dp), height the viewport's.
	width, height int
	dpr           float32
	dark          bool
	palette       [len(widgetThemeKeys)]string
	// The bubble's tokens: its button's, and its text's.
	buttonBg, buttonText string
	fontSize, lineHeight float64
	locale               string
	safe                 widget.SafeArea
	// stopped is the badge of a widget that stops, which its renderer
	// draws over its last frame.
	stopped string
	// preview is a bot's inline result not sent yet, data its state: no
	// input, no storage, nothing of the user (model.Widget.Preview).
	preview bool
	data    widget.Data
}

// widgetShot is a widget's first state: what paints it.
type widgetShot struct {
	spec    widgetSpec
	backend *widgetBackend
	list    litehtml.DisplayList
	// width and height are the widget's size as the renderer laid it out,
	// in CSS px; height within the bubble's bounds.
	width, height int
	// stopped is why the widget stopped, "" for one that did not: its
	// last frame is shown with a badge.
	stopped string
	// err is set for a state not drawn: nothing to paint.
	err error
	// boot is how long the boot took, from its start to the display list.
	boot time.Duration
	// layers are the compositor's, above list; nil for none.
	layers *widgetLayers
	// anchor is the edge that stays put when the height changes: "bottom"
	// moves what is above the bubble.
	anchor string
	// static is a first state booted and let go, the widget not alive.
	static bool
}

// widgetView is the widget of a row: the state it shows, the boot under way.
type widgetView struct {
	mu sync.Mutex
	// booting is the spec a boot runs for, ready the state it made last.
	booting *widgetSpec
	ready   *widgetShot
	// live is the widget alive, nil when it is not; retryAt is when a widget
	// not brought alive for want of room is tried again.
	live    *widgetLive
	retryAt time.Time
	// gone is set when the page lets the widget go: a boot that ends after
	// it lets its widget go at once.
	gone atomic.Bool

	// The window's:
	shown   *widgetShot
	painter *widgetPainter
	// ops are what the paint was recorded into, the view's own: a window
	// resets its frame's ops, and call is replayed in later frames.
	ops      op.Ops
	call     op.CallOp
	recorded struct {
		shot  *widgetShot
		scale float32
		under color.NRGBA
	}
	// dirty is set when a picture drawn off the frame came, for the paint
	// to be recorded again.
	dirty atomic.Bool
	// layerPaints are the compositor's layers recorded, by node.
	layerPaints map[int64]*layerPaint
	// told is the height told the store last, at toldAt.
	told   int
	toldAt time.Time
	// frameShot is the state this frame draws, taken before the history is
	// laid out to keep the anchored edge of a widget changing height in
	// place; seen is the frame of the page it was laid out on screen in.
	frameShot *widgetShot
	seen      int
	// serial numbers the presses over the widget; size is the widget's in
	// the window, as laid out last, at seenAt.
	serial int
	size   image.Point
	seenAt time.Time
}

// want starts the boot of spec's state, alive, unless it is the state
// there or one under way; o.invalidate is called when it is there.
func (v *widgetView) want(spec widgetSpec, o liveOptions, now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.booting != nil {
		return
	}
	if l := v.live; l != nil {
		if l.spec == spec && !l.isClosed() {
			return
		}
		// Let go, by the pool or for another spec: its last state is shown
		// until the next one is drawn.
		l.close()
		v.live = nil
		if s := l.state(); s != nil {
			v.ready = s
		}
	}
	if r := v.ready; r != nil && r.spec == spec {
		switch {
		case r.stopped != "", r.err != nil && !errors.Is(r.err, errNoRoom):
			// Stopped, or nothing to run it with: it stays so.
			return
		case errors.Is(r.err, errNoRoom) || r.static:
			if now.Before(v.retryAt) || stoppedTooOften(o.key) {
				return
			}
		}
	}
	s := spec
	v.booting = &s
	go func() {
		var shot *widgetShot
		var live *widgetLive
		deliver := func() {
			if live != nil && v.gone.Load() {
				live.close()
				live = nil
			}
			v.mu.Lock()
			v.ready, v.live, v.booting = shot, live, nil
			if live == nil {
				v.retryAt = time.Now().Add(2 * time.Second)
			}
			v.mu.Unlock()
			if o.invalidate != nil {
				o.invalidate()
			}
		}
		defer crash.Recover("widgets: booting a widget", func(e *crash.Panic) {
			shot, live = &widgetShot{spec: s, err: e}, nil
			deliver()
		})
		widgetBootSlots <- struct{}{}
		func() {
			defer func() { <-widgetBootSlots }()
			if !stoppedTooOften(o.key) {
				live, shot = bootLive(s, o)
			}
			if live == nil && (shot == nil || errors.Is(shot.err, errNoRoom)) {
				// Its first state, as step 5 drew it: no room to keep it alive,
				// or it stopped too often.
				shot = bootWidget(s)
				shot.static = true
			}
		}()
		deliver()
	}()
}

// state is the state made last, nil before the first: the widget's alive,
// or the one its boot made.
func (v *widgetView) state() *widgetShot {
	v.mu.Lock()
	l, ready := v.live, v.ready
	v.mu.Unlock()
	if l != nil {
		if s := l.state(); s != nil {
			return s
		}
	}
	return ready
}

// alive is the widget alive, nil when there is none.
func (v *widgetView) alive() *widgetLive {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.live != nil && v.live.isClosed() {
		return nil
	}
	return v.live
}

// widgetInstance is a widget booting: its host, its renderer, and the
// backend that holds its fonts and pictures.
type widgetInstance struct {
	host    *widget.Host
	r       *litehtml.Renderer
	backend *widgetBackend
}

// newWidgetInstance makes the instances of spec's widget, its
// configuration changed by tweak; Start boots it.
func newWidgetInstance(spec widgetSpec, tweak func(*widget.Config)) (*widgetInstance, error) {
	widgets, renderers, err := widgetRuntime()
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	b := newWidgetBackend(spec.dpr)
	r, err := renderers.NewRenderer(ctx, b, float64(spec.width), float64(spec.dpr), spec.dark)
	if err != nil {
		return nil, err
	}
	cfg := widget.DefaultConfig()
	cfg.Width, cfg.Height, cfg.DPR = float64(spec.width), float64(spec.height), float64(spec.dpr)
	cfg.Theme = "light"
	if spec.dark {
		cfg.Theme = "dark"
	}
	cfg.ThemeParams = make(map[string]string, len(widgetThemeKeys))
	for i, k := range widgetThemeKeys {
		cfg.ThemeParams[k] = spec.palette[i]
	}
	cfg.Tokens = widget.Tokens{
		Button:   map[string]string{"bg": spec.buttonBg, "text": spec.buttonText, "radius": "8px"},
		FontSize: spec.fontSize, LineHeight: spec.lineHeight,
		TextPadding: fmt.Sprintf("%dpx %dpx", int(bubblePadTop), int(bubblePadSide)),
	}
	cfg.Locale, cfg.SafeArea, cfg.StoppedLabel = spec.locale, spec.safe, spec.stopped
	// The wallet stays null: the client has none (sdk-v1.md §2.18), and
	// widget.DefaultConfig leaves it off.
	cfg.Message.Wallet = false
	if spec.preview {
		cfg.Message.Preview, cfg.Data = true, spec.data
	}
	if tweak != nil {
		tweak(&cfg)
	}
	h, err := widgets.NewHost(ctx, spec.html, cfg, litehtml.NewLayout(ctx, r))
	if err != nil {
		r.Close(ctx)
		return nil, err
	}
	return &widgetInstance{host: h, r: r, backend: b}, nil
}

// settleWidget waits for h's widget to load and settle: until its renderer
// is sent nothing for widgetQuiet, at most widgetSettle after the load.
func settleWidget(h *widget.Host) {
	if h.WaitLoaded(widgetLoadTimeout) {
		// Settled when the renderer is sent nothing for widgetQuiet.
		for deadline := time.Now().Add(widgetSettle); time.Now().Before(deadline); {
			var sent int
			h.Wait(0, func(r *widget.Record) bool { sent = r.Rendered; return true })
			if !h.Wait(widgetQuiet, func(r *widget.Record) bool { return r.Rendered != sent || r.Died != "" }) {
				break
			}
			if h.Record().Died != "" {
				break
			}
		}
	}
}

// bootWidget boots a widget, lets it settle, and keeps its first state,
// closing its instances.
func bootWidget(spec widgetSpec) *widgetShot {
	started := time.Now()
	shot := &widgetShot{spec: spec}
	in, err := newWidgetInstance(spec, nil)
	if err != nil {
		shot.err = err
		return shot
	}
	ctx := context.Background()
	h, r, b := in.host, in.r, in.backend
	defer r.Close(ctx)
	h.Start()
	settleWidget(h)
	var stopped string
	h.Wait(0, func(r *widget.Record) bool { stopped = r.Died; return true })
	h.Close()
	select {
	case <-h.Engine().Done():
	case <-time.After(widgetStopWait):
	}
	shot.stopped = stopped
	list, err := r.Paint(ctx)
	if err != nil {
		// The renderer failed: nothing to draw, the widget stopped.
		shot.err = err
		if shot.stopped == "" {
			shot.stopped = err.Error()
		}
		return shot
	}
	w, hh, err := r.Size(ctx)
	if err != nil {
		shot.err = err
		return shot
	}
	shot.backend, shot.list = b, list
	shot.width, shot.height = w, min(max(hh, model.WidgetMinHeight), model.WidgetMaxHeight)
	shot.boot = time.Since(started)
	return shot
}

// widgetPalette is the palette of a bubble, outgoing or not, in the
// scheme's colors, as the bubble draws its own text, links and time.
func widgetPalette(sc *token.Scheme, outgoing bool) [len(widgetThemeKeys)]string {
	bubble, text := sc.Surface.Color, sc.Surface.OnColor
	if outgoing {
		bubble, text = sc.PrimaryContainer.Color, sc.PrimaryContainer.OnColor
	}
	hex := func(c token.MatColor) string {
		n := c.AsNRGBA()
		return fmt.Sprintf("#%02x%02x%02x", n.R, n.G, n.B)
	}
	values := map[string]token.MatColor{
		"bg_color": bubble, "text_color": text, "hint_color": sc.SurfaceVariant.OnColor, "link_color": sc.Primary.Color,
		"button_color": sc.Primary.Color, "button_text_color": sc.Primary.OnColor, "secondary_bg_color": sc.SurfaceContainerHigh,
		"accent_text_color": sc.Primary.Color, "subtitle_text_color": sc.SurfaceVariant.OnColor, "destructive_text_color": sc.Error.Color,
		"section_bg_color": bubble, "section_header_text_color": sc.Primary.Color, "section_separator_color": sc.OutlineVariant,
		"header_bg_color": bubble, "bottom_bar_bg_color": bubble,
	}
	var p [len(widgetThemeKeys)]string
	for i, k := range widgetThemeKeys {
		p[i] = hex(values[k])
	}
	return p
}

// blendHex is a of alpha over b, opaque, as #rrggbb: the tokens take no
// translucent colours.
func blendHex(a, b token.MatColor, alpha float32) string {
	x, y := a.AsNRGBA(), b.AsNRGBA()
	mix := func(p, q uint8) uint8 {
		return uint8(math.Round(float64(p)*float64(alpha) + float64(q)*float64(1-alpha)))
	}
	return fmt.Sprintf("#%02x%02x%02x", mix(x.R, y.R), mix(x.G, y.G), mix(x.B, y.B))
}

// widgetWidth is how wide a widget of m is in a bubble at most most px
// wide, in dp: its anchor, or the bubble's width, within 200–600.
func widgetWidth(gtx layout.Context, w *model.Widget, most int) int {
	room := int(float32(most) / gtx.Metric.PxPerDp)
	width := min(room, model.WidgetMaxWidth)
	if w.Width > 0 {
		width = min(w.Width, width)
	}
	return max(width, model.WidgetMinWidth)
}

// widgetHeight is how high the widget of m is drawn, in dp: its anchor;
// or else the height its state settled at, the one kept, or the
// placeholder's; within 50–600. sure is false for the placeholder's.
func (p *chatPage) widgetHeight(m *model.Message, shot *widgetShot, width int) (height int, sure bool) {
	clamp := func(h int) int { return min(max(h, model.WidgetMinHeight), model.WidgetMaxHeight) }
	w := m.Widget
	switch {
	case w.Height > 0:
		return clamp(w.Height), true
	case shot != nil && shot.err == nil && shot.spec.width == width:
		return shot.height, true
	}
	if h, ok := p.widgetHeights[m.Key]; ok {
		return clamp(h), true
	}
	if w.Settled > 0 {
		return clamp(w.Settled), true
	}
	return widgetPlaceholderHeight, false
}

// widgetLayout draws the widget of the row's message, as wide as the bubble
// may be (the widget fills it), its time over its corner where the widget
// ends the bubble.
func (p *chatPage) widgetLayout(gtx layout.Context, r *messageRow, m *model.Message, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	width := widgetWidth(gtx, m.Widget, gtx.Constraints.Max.X)
	if r.widget == nil {
		r.widget = p.widgets.view(m.Key)
	}
	v := r.widget
	shot := v.frameShot
	v.frameShot = nil
	if shot == nil {
		shot = v.state()
	}
	if shot != nil && !p.measuring {
		v.shown = shot
	}
	if v.shown != nil {
		shot = v.shown
	}
	height, sure := p.widgetHeight(m, shot, width)
	if !sure && p.measuring {
		// The row is not as high as it will be.
		p.measurer.missing++
	}
	size := image.Pt(gtx.Dp(unit.Dp(width)), gtx.Dp(unit.Dp(height)))
	if !p.measuring {
		v.size, v.seenAt = size, time.Now()
	}
	inset := gtx.Dp(8)
	t := &r.time
	t.drawn = timeFits(*t, size, inset)

	if !p.measuring {
		spec := p.widgetSpec(gtx, m, width, l)
		if t.drawn {
			// The time over the widget's corner, its plate and margins.
			dp := func(px int) float64 { return math.Ceil(float64(px) / float64(gtx.Metric.PxPerDp)) }
			spec.safe = widget.SafeArea{Bottom: dp(t.size.Y + 2*inset), CornerRight: dp(t.size.X + 2*inset)}
		}
		// The pool's room comes back on the system's clock, as the boots run.
		v.want(spec, p.liveOptions(m), time.Now())
		p.widgets.watch(v, m.Key)
		if shot != nil && shot.err == nil && m.Widget.Height == 0 && shot.spec.width == width && v.told != shot.height {
			// Kept for the bubble to open at it next time: in the window at
			// once, in the store at most every widgetHeightEvery, as a widget
			// alive may change it every frame.
			if p.widgetHeights == nil {
				p.widgetHeights = map[model.MessageKey]int{}
			}
			p.widgetHeights[m.Key] = shot.height
			if now := time.Now(); v.told == 0 || now.Sub(v.toldAt) >= widgetHeightEvery {
				v.told, v.toldAt = shot.height, now
				if s, ok := p.source.(model.WidgetStore); ok && m.Widget.Settled != shot.height && !m.Local() {
					s.SetWidgetHeight(m.Key, shot.height)
				}
			} else {
				gtx.Execute(op.InvalidateCmd{At: v.toldAt.Add(widgetHeightEvery)})
			}
		}
	}
	live := v.alive()
	if live != nil && !p.measuring {
		// A preview takes no input: a tap on it is its list's.
		if !live.spec.preview {
			p.widgetInput(gtx, v, live)
		}
		p.widgetSeen(gtx, v, live, m, l)
	}

	// The widget fills the bubble, clipped by its corners.
	c := r.corners
	if t.size.X > 0 && !t.drawn {
		c.se, c.sw = 0, 0
	}
	defer clip.RRect{Rect: image.Rectangle{Max: size}, NW: c.nw, NE: c.ne, SE: c.se, SW: c.sw}.Push(gtx.Ops).Pop()
	under := sc.Surface.Color
	if m.Outgoing {
		under = sc.PrimaryContainer.Color
	}
	switch {
	case p.measuring:
	case shot == nil || shot.err != nil:
		// The placeholder, until the first state is drawn.
		fillRect(gtx, sc.SurfaceContainerHigh, size)
	default:
		p.paintWidget(gtx, v, shot, under.AsNRGBA())
	}
	if live != nil && !p.measuring {
		// The widget's own area: what the pointer does over it is its.
		area := clip.Rect{Max: size}.Push(gtx.Ops)
		event.Op(gtx.Ops, v)
		live.pointerCursor().Add(gtx.Ops)
		area.Pop()
	}
	lift := 0
	switch {
	case p.measuring || shot == nil:
	case shot.err != nil:
		// Nothing of it to draw: the badge on the placeholder.
		widgetStoppedBadge(gtx, l, size, inset)
	case shot.stopped != "":
		// Its renderer drew the badge in its corner (twidget's, 6 px in):
		// the time goes over it.
		lift = min(gtx.Dp(widgetBadgeHeight), max(0, size.Y-2*inset-t.size.Y))
	}
	if t.drawn {
		offset(gtx, image.Pt(size.X-inset-t.size.X, size.Y-inset-lift-t.size.Y), func(gtx layout.Context) layout.Dimensions {
			t.call.Add(gtx.Ops)
			return layout.Dimensions{Size: t.size}
		})
	}
	return layout.Dimensions{Size: size}
}

// widgetSpec is the spec of the state m's widget is drawn in, width dp
// wide, in the frame's theme and text size.
func (p *chatPage) widgetSpec(gtx layout.Context, m *model.Message, width int, l localization.Catalog) widgetSpec {
	sc := scheme(gtx)
	theme := wdk.GetMaterialTheme(gtx)
	ty := theme.Typescale[token.TypestyleBodyLarge]
	dpr := gtx.Metric.PxPerDp
	bubble := sc.Surface.Color
	if m.Outgoing {
		bubble = sc.PrimaryContainer.Color
	}
	s := widgetSpec{
		html: m.Widget.HTML, width: width, height: model.WidgetMaxHeight, dpr: dpr,
		dark:     token.IsDarkColorSet(sc.Surface),
		palette:  widgetPalette(sc, m.Outgoing),
		buttonBg: blendHex(sc.Primary.Color, bubble, 0.12), buttonText: blendHex(sc.Primary.Color, bubble, 1),
		locale: string(l.Language()), stopped: l.T("history.widget_stopped"),
	}
	if m.Widget.Height > 0 {
		s.height = min(max(m.Widget.Height, model.WidgetMinHeight), model.WidgetMaxHeight)
	}
	if m.Widget.Preview {
		s.preview = true
		if m.Widget.ChatData != "" {
			s.data.ChatData = &m.Widget.ChatData
		}
		if m.Widget.PublicData != "" {
			s.data.PublicData = &m.Widget.PublicData
		}
	}
	// The message text's size and line, in CSS px (dp).
	if sp := float64(ty.Size); sp > 0 && dpr > 0 {
		s.fontSize = math.Round(sp*float64(gtx.Metric.PxPerSp)/float64(dpr)*10) / 10
		s.lineHeight = math.Round(float64(ty.LineHeight)/sp*100) / 100
	}
	return s
}

// paintWidget paints shot, recorded once and replayed while it is the
// same and no picture drawn off the frame came.
func (p *chatPage) paintWidget(gtx layout.Context, v *widgetView, shot *widgetShot, under color.NRGBA) {
	scale := gtx.Metric.PxPerDp
	rec := &v.recorded
	if v.painter == nil || v.painter.backend != shot.backend {
		v.painter = newWidgetPainter(shot.backend)
		invalidate := p.invalidate
		v.painter.invalidate = func() {
			v.dirty.Store(true)
			if invalidate != nil {
				invalidate()
			}
		}
		rec.shot = nil
	}
	redo := v.dirty.Swap(false)
	if redo || rec.shot != shot || rec.scale != scale || rec.under != under {
		// The list was laid out at the dpr of the boot: drawn at another
		// scale, it is scaled.
		v.ops.Reset()
		macro := op.Record(&v.ops)
		zoom := scale / shot.spec.dpr
		st := op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(zoom, zoom))).Push(&v.ops)
		v.painter.paint(&v.ops, wdk.GetMaterialTheme(gtx).TextShaper, shot.list, widgetPaint{
			Scale: shot.spec.dpr, Size: f32.Pt(float32(shot.width), float32(shot.height)), Under: under,
		})
		st.Pop()
		v.call = macro.Stop()
		rec.shot, rec.scale, rec.under = shot, scale, under
	}
	v.call.Add(gtx.Ops)
	if shot.layers != nil && p.paintLayers(gtx, v, shot, under, redo) {
		// A layer moves: the next frame draws it further on.
		gtx.Execute(op.InvalidateCmd{})
	}
}

// widgetBadgeHeight is how far over the bottom of a stopped widget the
// badge its renderer draws reaches: 6 px in, 11 px text of 1.3 lines, 2 px
// over and under it, and a gap.
const widgetBadgeHeight = 6 + 15 + 4 + 4

// widgetStoppedBadge draws the "Widget stopped" badge over a widget that
// stopped before it drew anything, in its bottom left corner, the time
// being in its right.
func widgetStoppedBadge(gtx layout.Context, l localization.Catalog, size image.Point, inset int) {
	sc := scheme(gtx)
	macro := op.Record(gtx.Ops)
	cgtx := gtx
	cgtx.Constraints = layout.Constraints{Max: image.Pt(max(0, size.X-2*inset), size.Y)}
	dims := layout.Inset{Top: 2, Bottom: 2, Left: 7, Right: 7}.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
		return label(gtx, l.T("history.widget_stopped"), token.TypestyleLabelMedium, sc.InverseSurface.OnColor, 1)
	})
	call := macro.Stop()
	offset(gtx, image.Pt(inset, size.Y-inset-dims.Size.Y), func(gtx layout.Context) layout.Dimensions {
		fillRounded(gtx, sc.InverseSurface.Color.SetOpacity(0.55), dims.Size, dims.Size.Y/2)
		call.Add(gtx.Ops)
		return dims
	})
}

// widgetUnsupported is the line of a widget's message that shows no widget:
// widgets off, or a payload that did not inflate.
func widgetUnsupported(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	return label(gtx, l.T("history.unsupported"), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 0)
}
