// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/litehtml"
	"komarugram/pkg/widget"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/pointer"
)

// harnessClock is the widgets' clock in the history's harness: it moves a
// frame's time with each frame the harness draws (AGENTS.md, "Tests").
type harnessClock struct {
	mu     sync.Mutex
	now    time.Duration
	timers []*harnessTimer
}

type harnessTimer struct {
	at   time.Duration
	f    func()
	done bool
}

func (c *harnessClock) Now() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *harnessClock) AfterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &harnessTimer{at: c.now + d, f: f}
	c.timers = append(c.timers, t)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		was := !t.done
		t.done = true
		return was
	}
}

// advance moves the clock by d, and calls the timers due, in their order.
func (c *harnessClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now += d
	var due []*harnessTimer
	kept := c.timers[:0]
	for _, t := range c.timers {
		switch {
		case t.done:
		case t.at <= c.now:
			t.done = true
			due = append(due, t)
		default:
			kept = append(kept, t)
		}
	}
	c.timers = kept
	c.mu.Unlock()
	slices.SortStableFunc(due, func(a, b *harnessTimer) int { return int(a.at - b.at) })
	for _, t := range due {
		t.f()
	}
}

// withHarnessClock gives the widgets booted from now on the test's clock.
func withHarnessClock(t *testing.T) *harnessClock {
	c := &harnessClock{}
	widgetClock = c
	t.Cleanup(func() { widgetClock = nil })
	return c
}

// aliveHTML is a widget of the tests': a button that counts its clicks,
// one that opens a link, one that copies, an element that claims every
// press (touch-action: none) and one that claims none, each telling in its
// text what it got.
const aliveHTML = `<!doctype html><html><body style="margin:0">
<div id="count" style="height:40px">clicks 0</div>
<div id="link" style="height:40px">link</div>
<div id="copy" style="height:40px">copy</div>
<div id="mine" style="height:40px;touch-action:none">mine</div>
<div id="free" style="height:40px">free</div>
<div id="text" style="height:40px;user-select:text">select these words</div>
<script>
let n = 0;
const $ = (id) => document.getElementById(id);
$('count').addEventListener('click', () => { n++; $('count').textContent = 'clicks ' + n; });
$('link').addEventListener('click', () => TelegramWidget.openLink('https://example.com/a/b?c=1#d'));
$('copy').addEventListener('click', () => TelegramWidget.copyText('a text to copy'));
$('mine').addEventListener('contextmenu', () => { $('mine').textContent = 'mine menu'; });
$('free').addEventListener('pointercancel', () => { $('free').textContent = 'free cancelled'; });
</script></body></html>`

// newAliveHarness is the widget harness with html as message 2's widget,
// on the test's clock, drawn until the widget is alive.
func newAliveHarness(t *testing.T, html string) (*menuHarness, *widgetView, *widgetLive) {
	t.Helper()
	return newAliveHarnessOf(t, &model.Widget{HTML: html})
}

func newAliveHarnessOf(t *testing.T, w *model.Widget) (*menuHarness, *widgetView, *widgetLive) {
	t.Helper()
	withHarnessClock(t)
	h, _ := newWidgetHarness(t, model.Message{Kind: model.MessageWidget, Widget: w}, false)
	// The first boot compiles the engines and the renderer.
	for deadline := time.Now().Add(time.Minute); ; {
		h.frame()
		if r := h.page.rows[2]; r != nil && r.widget != nil && r.widget.shown != nil {
			if l := r.widget.alive(); l != nil {
				h.frame()
				return h, r.widget, l
			}
			if s := r.widget.shown; s.err != nil || s.stopped != "" {
				t.Fatalf("the widget is not alive: %v %q", s.err, s.stopped)
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the widget was not drawn")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// widgetAt is a point of message 2's widget, x and y in its CSS px, in
// the page.
func (h *menuHarness) widgetAt(v *widgetView, x, y float32) f32.Point {
	box := h.rowBox(2)
	return f32.Pt(float32(box.Min.X)+x, float32(box.Max.Y-v.size.Y)+y)
}

// shows tells whether v's widget draws text with s, its words and spaces
// drawn apart as twidget measures them.
func shows(v *widgetView, s string) bool {
	shot := v.state()
	if shot == nil {
		return false
	}
	var all strings.Builder
	for _, c := range shot.list {
		if c.Kind == litehtml.Text {
			all.WriteString(strings.ReplaceAll(c.Text, " ", ""))
		}
	}
	return strings.Contains(all.String(), strings.ReplaceAll(s, " ", ""))
}

// texts is the text v's widget draws, for a failure's message.
func texts(v *widgetView) string {
	shot := v.state()
	if shot == nil {
		return "no state"
	}
	var all []string
	for _, c := range shot.list {
		if c.Kind == litehtml.Text {
			all = append(all, c.Text)
		}
	}
	return strings.Join(all, " ")
}

// A widget alive takes the clicks Go delivers: its handlers run and it
// draws what they did. A link it opens is shown in full to be confirmed,
// and a copy says what it copied; a press its renderer says was the user's
// that Go did not deliver lets nothing out of the bubble.
func TestWidgetAliveInput(t *testing.T) {
	h, v, l := newAliveHarness(t, aliveHTML)
	h.press(pointer.ButtonPrimary, h.widgetAt(v, 30, 20))
	waitFor(t, "the click counted", h.frame, func() bool { return shows(v, "clicks 1") })

	h.press(pointer.ButtonPrimary, h.widgetAt(v, 30, 60))
	waitFor(t, "the link shown", h.frame, func() bool { return h.page.link != "" })
	if got := h.page.link; got != "https://example.com/a/b?c=1#d" {
		t.Fatalf("the link shown is %q, want it whole", got)
	}
	h.page.linkModal.Close()
	h.frames(30)
	h.page.link = ""

	h.press(pointer.ButtonPrimary, h.widgetAt(v, 30, 100))
	waitFor(t, "the copy told", h.frame, func() bool { return strings.Contains(h.page.toast.Text(), "a text to copy") })

	// A mouse drag over text the widget lets be selected selects it, for the
	// copy command.
	from := h.widgetAt(v, 2, 220)
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: from, Time: time.Duration(h.now.UnixNano())})
	h.frame()
	for x := float32(10); x <= 200; x += 10 {
		h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: from.Add(f32.Pt(x, 0)), Time: time.Duration(h.now.UnixNano())})
		h.frame()
	}
	h.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: from.Add(f32.Pt(200, 0)), Time: time.Duration(h.now.UnixNano())})
	waitFor(t, "the text selected", h.frame, func() bool { return strings.Contains(h.page.widgetSelection(), "select") })

	// The renderer telling of a click Go never delivered: the engine takes it
	// as the user's, the client lets no link out for it. What the last press
	// Go delivered let out has expired by then.
	widgetClock.(*harnessClock).advance(widgetTapFor + time.Second)
	_, _, before := l.liveStats()
	ev := `{"type":"click","targetId":%d,"detail":1,"button":0,"isPrimary":true,"pointerType":"mouse","clientX":30,"clientY":60}`
	for id := 1; id < 12; id++ {
		l.host.Input(fmt.Sprintf(`{"type":"pointerdown","targetId":%d,"button":0,"isPrimary":true,"pointerType":"mouse"}`, id), true)
		l.host.Input(fmt.Sprintf(ev, id), true)
	}
	waitFor(t, "the link refused", h.frame, func() bool { _, _, refused := l.liveStats(); return refused > before })
	h.frames(10)
	if h.page.link != "" {
		t.Fatalf("a link opened without a press Go delivered: %q", h.page.link)
	}
}

// A press over a widget is the arbiter's: a right click over what claims
// nothing opens the message menu and the widget's press is cancelled; over
// touch-action: none it is the widget's own menu, and the message menu stays
// closed. A touch that drags up and down is the history's: the widget gets
// pointercancel.
func TestWidgetGestures(t *testing.T) {
	h, v, l := newAliveHarness(t, aliveHTML)
	h.press(pointer.ButtonSecondary, h.widgetAt(v, 30, 140))
	waitFor(t, "the widget's menu", h.frame, func() bool { return shows(v, "mine menu") })
	h.frames(15)
	if h.page.messageMenu.open {
		t.Fatal("the message menu opened over touch-action: none")
	}

	h.press(pointer.ButtonSecondary, h.widgetAt(v, 30, 180))
	waitFor(t, "the message menu", h.frame, func() bool { return h.page.messageMenu.open })
	waitFor(t, "the widget's press cancelled", h.frame, func() bool { return shows(v, "free cancelled") })
	h.page.closeMenu()
	h.frames(2)

	// A finger: the arbiter takes a vertical drag for the history.
	l.send(liveInput{kind: livePress, x: 30, y: 180, t: l.now(), pointer: 7, serial: 99})
	l.send(liveInput{kind: liveMove, x: 31, y: 200, t: l.now(), pointer: 7})
	l.send(liveInput{kind: liveMove, x: 31, y: 230, t: l.now(), pointer: 7})
	waitFor(t, "a scroll's verdict", h.frame, func() bool {
		v, ok := l.verdictFor(99)
		return ok && !v.widget && v.action == widget.Scroll
	})
	// A finger held over what claims nothing is the bubble's menu.
	l.send(liveInput{kind: livePress, x: 30, y: 180, t: l.now(), pointer: 8, serial: 100})
	waitFor(t, "the hold's menu", h.frame, func() bool {
		v, ok := l.verdictFor(100)
		return ok && !v.widget && v.action == widget.Menu
	})
	l.send(liveInput{kind: liveRelease, x: 30, y: 180, t: l.now(), pointer: 8})
}

// A widget off screen is told so: its frames stop until it is seen again,
// and it is kept warm, not booted anew.
func TestWidgetPausesOffScreen(t *testing.T) {
	const raf = `<!doctype html><html><body style="margin:0"><div id="bar" style="height:60px;width:10px;background:#c33"></div>
<script>let f = 0; function loop() { f++; document.getElementById('bar').style.width = (10 + f % 150) + 'px'; requestAnimationFrame(loop); } requestAnimationFrame(loop);</script></body></html>`
	h, v, l := newAliveHarness(t, raf)
	frames := func() int { return l.host.Record().FrameRequests }
	start := frames()
	waitFor(t, "frames while seen", h.frame, func() bool { return frames() > start+10 })
	paints, _, _ := l.liveStats()
	if paints < 2 {
		t.Fatalf("%d paints while the widget animates", paints)
	}
	// Scrolled away: the row is not laid out.
	h.page.list.Position.First, h.page.list.Position.Offset = 12, 0
	h.frames(3)
	if l.shown.Load() {
		t.Fatal("the widget off screen is told it is seen")
	}
	stopped := frames()
	h.frames(30)
	if got := frames(); got > stopped+1 {
		t.Fatalf("%d frames ran off screen", got-stopped)
	}
	h.page.list.Position.First, h.page.list.Position.Offset, h.page.list.Position.BeforeEnd = 0, 0, true
	h.frames(2)
	if v.alive() != l {
		t.Fatal("the widget was booted anew, not kept warm")
	}
	waitFor(t, "frames again", h.frame, func() bool { return frames() > stopped+10 })
}

// No more widgets are alive than maxLiveWidgets, however many the history
// shows: those scrolled away give their room, and come back booted anew.
// The memory a widget alive holds of the sandbox's budget is logged.
func TestWidgetPoolBound(t *testing.T) {
	withHarnessClock(t)
	const n = 14
	html := `<!doctype html><html><body style="margin:0"><div style="height:120px">widget</div></body></html>`
	h := newMenuHarnessOn(t, func(_ *menuStore, m []model.Message) {
		for i := range n {
			at := &m[i]
			at.Kind, at.Text = model.MessageWidget, ""
			at.Widget = &model.Widget{HTML: html, Height: 120}
		}
	}, nil)
	widgets, _, err := widgetRuntime()
	if err != nil {
		t.Skip(err)
	}
	most, memory := 0, uint64(0)
	alive := func() int {
		c := liveCount()
		if c > most {
			most = c
			memory = widgets.Memory()
		}
		if c > maxLiveWidgets {
			t.Fatalf("%d widgets alive, at most %d", c, maxLiveWidgets)
		}
		return c
	}
	for first := 0; first < n; first += 2 {
		h.page.list.Position.First, h.page.list.Position.Offset, h.page.list.Position.BeforeEnd = first, 0, true
		deadline := time.Now().Add(time.Minute)
		for {
			h.frame()
			alive()
			if r := h.page.rows[model.MessageID(first+1)]; r != nil && r.widget != nil && r.widget.alive() != nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the widget at %d was not brought alive", first)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	t.Logf("at most %d widgets alive, %.1f MB of the sandbox's budget then, %.1f MB a widget", most, float64(memory)/1e6, float64(memory)/1e6/float64(max(most, 1)))
	if most < 2 {
		t.Fatalf("at most %d widgets alive", most)
	}
	h.page.Close()
	// A page closed is laid out no more.
	waitFor(t, "the widgets let go", func() { time.Sleep(5 * time.Millisecond) }, func() bool { return liveCount() == 0 })
}

// A widget's localStorage is written to the store when the widget is let go,
// and a widget booted anew reads it.
func TestWidgetStorageKept(t *testing.T) {
	const notes = `<!doctype html><html><body style="margin:0"><div id="n" style="height:60px">none</div>
<script>
const el = document.getElementById('n');
el.textContent = 'kept ' + (localStorage.getItem('n') || '0');
el.addEventListener('click', () => { const v = +(localStorage.getItem('n') || 0) + 1; localStorage.setItem('n', String(v)); el.textContent = 'kept ' + v; });
</script></body></html>`
	withHarnessClock(t)
	var store *widgetStorageStore
	h := newMenuHarnessOn(t, func(_ *menuStore, m []model.Message) {
		at := &m[1]
		at.Kind, at.Text, at.Widget = model.MessageWidget, "", &model.Widget{HTML: notes}
	}, func(s *menuStore) model.ConversationStore {
		store = &widgetStorageStore{widgetHeightStore: widgetHeightStore{menuStore: s, heights: map[model.MessageKey]int{}}, kept: map[model.MessageKey]map[string]string{}}
		return store
	})
	v := waitWidget(t, h)
	if !shows(v, "kept 0") {
		t.Fatalf("the widget shows %q", texts(v))
	}
	h.press(pointer.ButtonPrimary, h.widgetAt(v, 30, 20))
	waitFor(t, "the click kept", h.frame, func() bool { return shows(v, "kept 1") })
	key := h.page.rows[2].shown.Key
	h.page.Close()
	waitFor(t, "the storage written", func() { time.Sleep(5 * time.Millisecond) }, func() bool { return store.local(key)["n"] == "1" })

	// The message as the cache has it now, in a page made anew; and in this
	// process its storage is known anyway.
	forgetStorage(widgetStorageKey{store: storeIdentity(store), key: key})
	again := newMenuHarnessOn(t, func(_ *menuStore, m []model.Message) {
		at := &m[1]
		at.Kind, at.Text, at.Widget = model.MessageWidget, "", &model.Widget{HTML: notes, LocalStorage: store.local(key)}
	}, nil)
	w := waitWidget(t, again)
	if !shows(w, "kept 1") {
		t.Fatalf("the widget booted anew shows %q", texts(w))
	}
}

// widgetStorageStore keeps what widgets commit to their localStorage, as
// tgstore's cache does.
type widgetStorageStore struct {
	widgetHeightStore
	kept map[model.MessageKey]map[string]string
}

func (s *widgetStorageStore) SetWidgetStorage(key model.MessageKey, local map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kept[key] = local
}

func (s *widgetStorageStore) local(key model.MessageKey) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.kept[key]
}

// listHash is what v's widget draws now, as a value to compare.
func listHash(v *widgetView) string {
	shot := v.state()
	if shot == nil {
		return ""
	}
	// A command's String leaves its text out. The compositor's layers are
	// where they are now.
	var layers []string
	if ls := shot.layers; ls != nil {
		now := ls.clock + time.Since(ls.at).Seconds()
		for i := range ls.layers {
			m, o, _ := trackAt(&ls.layers[i].Track, now)
			layers = append(layers, fmt.Sprintf("%d %v %.3f %v", ls.layers[i].ID, m, o, ls.contents[i]))
		}
	}
	return fmt.Sprintf("%d %v %s %v", shot.height, shot.list, texts(v), layers)
}

// The compat corpus's widgets that take input or animate, alive in the
// history: each is tapped over a grid of its points (dragged, for drag),
// or drawn for its frames, and must draw something new, with no error in
// its console. They are read from the widget-sandbox checkout
// KOMARUGRAM_WIDGET_JS points into.
func TestCompatWidgetsAlive(t *testing.T) {
	js := os.Getenv("KOMARUGRAM_WIDGET_JS")
	if js == "" {
		t.Skip("set KOMARUGRAM_WIDGET_JS to widget-sandbox's packages/desktop/WidgetJS")
	}
	dir := filepath.Join(js, "..", "..", "..", "corpus", "compat")
	for _, name := range []string{"tabs", "calculator", "stepper", "drag", "quiz-buttons", "notes-storage", "clock", "css-animation", "raf-animation"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(dir, name+".html"))
			if err != nil {
				t.Fatal(err)
			}
			h, v, l := newAliveHarness(t, string(data))
			before := listHash(v)
			size := v.size
			changes := 0
			check := func() {
				if now := listHash(v); now != before {
					changes++
					before = now
				}
			}
			started := time.Now()
			switch name {
			case "drag":
				for _, y := range []float32{0.3, 0.5, 0.7} {
					from := h.widgetAt(v, float32(size.X)*0.2, float32(size.Y)*y)
					h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: from, Time: time.Duration(h.now.UnixNano())})
					h.frame()
					for i := 1; i <= 10; i++ {
						at := from.Add(f32.Pt(float32(i)*float32(size.X)*0.06, 0))
						h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at, Time: time.Duration(h.now.UnixNano())})
						h.frame()
					}
					h.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: from.Add(f32.Pt(float32(size.X)*0.6, 0)), Time: time.Duration(h.now.UnixNano())})
					h.frames(3)
					check()
				}
			case "clock", "css-animation", "raf-animation":
				var frames int
				var frameTook time.Duration
				for deadline := time.Now().Add(1500 * time.Millisecond); time.Now().Before(deadline); {
					at := time.Now()
					h.frame()
					frameTook += time.Since(at)
					frames++
					check()
					time.Sleep(4 * time.Millisecond)
				}
				t.Logf("%s: the window's frames, laid out and recorded, %.2f ms each", name, float64(frameTook.Microseconds())/1000/float64(frames))
				if dir := os.Getenv("WIDGET_PNG_DIR"); dir != "" && name == "css-animation" {
					// The compositor's layers, drawn at moments apart.
					for i := range 4 {
						h.frame()
						img, _, _, err := drawFrames(h.ops, image.Pt(500, 700))
						if err != nil {
							t.Skip("no GPU:", err)
						}
						if err := writePNG(filepath.Join(dir, fmt.Sprintf("alive-%s-%d.png", name, i)), img); err != nil {
							t.Fatal(err)
						}
						time.Sleep(130 * time.Millisecond)
					}
				}
			default:
				for y := float32(12); y < float32(size.Y)-8; y += 30 {
					// Not at the middle: the calculator's keys have a gap there.
					for _, x := range []float32{0.3, 0.42, 0.58, 0.7} {
						h.press(pointer.ButtonPrimary, h.widgetAt(v, float32(size.X)*x, y))
						h.frames(4)
						check()
					}
				}
			}
			waitFor(t, "what the widget drew", func() { h.frame(); check() }, func() bool { return changes > 0 })
			took := time.Since(started)
			rec := l.host.Record()
			for _, log := range rec.Logs {
				if log.Level == "error" {
					t.Errorf("the console: %s", log.Text)
				}
			}
			if st := l.host.State(); st.Died != "" {
				t.Fatalf("stopped: %s", st.Died)
			}
			paints, paintTook, _ := l.liveStats()
			t.Logf("%s: %d changes drawn in %v, %d paints of the renderer, %.2f ms each, %d frames asked", name, changes, took.Round(time.Millisecond), paints, float64(paintTook.Microseconds())/1000/float64(max(paints, 1)), rec.FrameRequests)
		})
	}
}

// A widget that blurs what moves is drawn blurred at every frame once its
// first picture came: the slot's last picture while the next is made, off
// the frame. The pictures made a second are logged: what the blur keeps up
// with.
func TestWidgetBlurAnimates(t *testing.T) {
	const blur = `<!doctype html><html><body style="margin:0"><div style="height:120px;position:relative">
<div id="box" style="position:absolute;top:30px;left:10px;width:80px;height:60px;background:#36c;filter:blur(4px)">blur</div></div>
<script>let f = 0; function loop() { f++; document.getElementById('box').style.left = (10 + (f * 3) % 200) + 'px'; requestAnimationFrame(loop); } requestAnimationFrame(loop);</script></body></html>`
	h, v, l := newAliveHarness(t, blur)
	if _, err := headlessProbe(); err != nil {
		t.Skip("no GPU:", err)
	}
	waitFor(t, "a first picture", h.frame, func() bool {
		return v.painter != nil && v.painter.blurStats.fresh+v.painter.blurStats.stale > 0
	})
	p := v.painter
	missing := p.blurStats.missing
	jobs, took := p.jobs.done, p.jobs.took
	paints, _, _ := l.liveStats()
	started := time.Now()
	for time.Since(started) < 2*time.Second {
		h.frame()
		time.Sleep(8 * time.Millisecond)
	}
	elapsed := time.Since(started).Seconds()
	p.jobs.mu.Lock()
	jobs, took = p.jobs.done-jobs, p.jobs.took-took
	p.jobs.mu.Unlock()
	after, paintTook, _ := l.liveStats()
	t.Logf("%.0f states painted a second, %.0f pictures made a second (%.1f ms each), %d frames blurred fresh, %d with the last picture, %d without; the renderer's paints %.2f ms", float64(after-paints)/elapsed, float64(jobs)/elapsed,
		float64(took.Microseconds())/1000/float64(max(jobs, 1)), p.blurStats.fresh, p.blurStats.stale, p.blurStats.missing-missing, float64(paintTook.Microseconds())/1000/float64(max(after, 1)))
	if after-paints < 10 {
		t.Fatalf("%d states painted in %.1f s", after-paints, elapsed)
	}
	if p.blurStats.missing != missing {
		t.Fatalf("%d frames drew the blurred box without its blur", p.blurStats.missing-missing)
	}
}

// headlessProbe tells whether a headless GPU context can be made.
func headlessProbe() (bool, error) {
	w, err := headless.NewWindow(4, 4)
	if err != nil {
		return false, err
	}
	w.Release()
	return true, nil
}

// The wallet stays null: the client has none. A widget that asks for it
// is refused and goes on. A bot's inline result before it is sent is a
// preview: it runs with its state, knows it is one, and takes no tap.
func TestWidgetPreviewAndWallet(t *testing.T) {
	const page = `<!doctype html><html><body style="margin:0"><div id="out" style="height:160px">-</div>
<script>
const w = TelegramWidget, out = document.getElementById('out');
const said = 'preview ' + w.isPreview + ' wallet ' + String(w.wallet) + ' chat ' + w.chatData;
out.textContent = said;
document.body.addEventListener('click', () => {
  out.textContent = said + ' tapped';
  w.request('pay', { wallet: true }).then(() => { out.textContent = said + ' paid'; },
    (e) => { out.textContent = said + ' refused ' + (e && (e.code || e.message)); });
});
</script></body></html>`
	t.Run("message", func(t *testing.T) {
		h, v, l := newAliveHarnessOf(t, &model.Widget{HTML: page})
		waitFor(t, "the wallet null", h.frame, func() bool { return shows(v, "preview false wallet null") })
		h.press(pointer.ButtonPrimary, h.widgetAt(v, 30, 40))
		waitFor(t, "the request refused", h.frame, func() bool { return shows(v, "refused NOT_ALLOWED") })
		if st := l.host.State(); st.Died != "" {
			t.Fatalf("stopped: %s", st.Died)
		}
	})
	t.Run("preview", func(t *testing.T) {
		h, v, l := newAliveHarnessOf(t, &model.Widget{HTML: page, Preview: true, ChatData: "state"})
		waitFor(t, "the preview's state", h.frame, func() bool { return shows(v, "preview true wallet null chat state") })
		h.press(pointer.ButtonPrimary, h.widgetAt(v, 30, 40))
		h.frames(20)
		if shows(v, "tapped") || shows(v, "refused") {
			t.Fatal("a preview took a tap")
		}
		if n := len(l.host.Record().WalletCalls); n != 0 {
			t.Fatalf("%d wallet calls", n)
		}
	})
}
