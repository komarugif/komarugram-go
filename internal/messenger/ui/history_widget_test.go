// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// widgetHeightStore is the harness's store that keeps the heights widgets
// settle at, as tgstore's cache does.
type widgetHeightStore struct {
	*menuStore
	mu      sync.Mutex
	heights map[model.MessageKey]int
}

func (s *widgetHeightStore) SetWidgetHeight(key model.MessageKey, height int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heights[key] = height
}

func (s *widgetHeightStore) height(key model.MessageKey) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.heights[key]
}

// newWidgetHarness is the menu harness whose second message, at the top of
// the view, is the demo's widget message w.
func newWidgetHarness(t *testing.T, w model.Message, dark bool) (*menuHarness, *widgetHeightStore) {
	var store *widgetHeightStore
	h := newMenuHarnessOn(t, func(_ *menuStore, m []model.Message) {
		at := &m[1]
		at.Kind, at.Widget, at.Outgoing, at.Text = w.Kind, w.Widget, w.Outgoing, w.Text
	}, func(s *menuStore) model.ConversationStore {
		store = &widgetHeightStore{menuStore: s, heights: map[model.MessageKey]int{}}
		return store
	})
	h.dark = dark
	return h, store
}

// waitWidget draws frames until the row of the second message shows its
// widget's first state, and the pictures drawn off the frame are there.
func waitWidget(t *testing.T, h *menuHarness) *widgetView {
	t.Helper()
	// The first boot compiles the engines and the renderer.
	for deadline := time.Now().Add(time.Minute); ; {
		h.frame()
		if r := h.page.rows[2]; r != nil && r.widget != nil && r.widget.shown != nil && (r.widget.painter == nil || !r.widget.painter.pending()) {
			// The state of the row as it is now, not one of a frame before
			// the harness was made wider.
			v := r.widget
			v.mu.Lock()
			latest := v.booting == nil && v.ready == v.shown
			v.mu.Unlock()
			if latest {
				h.frame()
				return v
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the widget was not drawn")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A widget boots off the window's goroutine and shows its first state; the
// height it settled at is told the store, it stays alive while seen and is
// let go with its page, and its bubble opens at that height before it boots
// again.
// About 4 s: the engines are compiled for the first widget.
func TestWidgetBubble(t *testing.T) {
	demo := mockstore.DemoWidgets()
	h, store := newWidgetHarness(t, demo[0], false)
	before := h.page.rows[2]
	if before == nil || before.widget == nil {
		t.Fatal("no widget in the row")
	}
	// Until its first state, the placeholder.
	if got := before.bodySize.Y; got < widgetPlaceholderHeight {
		t.Fatalf("the bubble before the widget's state is %d px high, want the placeholder's %d at least", got, widgetPlaceholderHeight)
	}
	v := waitWidget(t, h)
	shot := v.shown
	if shot.err != nil || shot.stopped != "" || len(shot.list) == 0 {
		t.Fatalf("the widget's first state: err %v, stopped %q, %d commands", shot.err, shot.stopped, len(shot.list))
	}
	key := h.page.rows[2].shown.Key
	if got := store.height(key); got != shot.height {
		t.Fatalf("the store was told %d, the widget settled at %d", got, shot.height)
	}
	// Seen, it stays alive; its engine, validator and renderer are let go
	// with the page.
	if v.alive() == nil {
		t.Fatal("the widget seen is not alive")
	}
	h.page.Close()
	widgets, _, _ := widgetRuntime()
	for deadline := time.Now().Add(5 * time.Second); liveCount() != 0 || widgets.Memory() != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d widgets alive, holding %d bytes, after their page closed", liveCount(), widgets.Memory())
		}
	}
	// A page made anew, as the window's next time, opens the bubble at the
	// height kept, before its widget boots.
	settled := demo[0]
	w := *settled.Widget
	w.Settled = store.height(key)
	settled.Widget = &w
	again, _ := newWidgetHarness(t, settled, false)
	if r := again.page.rows[2]; r == nil || r.widget.shown != nil {
		t.Fatal("the widget was drawn before it booted")
	} else if r.bodySize.Y != h.page.rows[2].bodySize.Y {
		t.Fatalf("the bubble opens %d px high, %d once drawn", r.bodySize.Y, h.page.rows[2].bodySize.Y)
	}
}

// With widgets off, a widget's message is unsupported media with its
// caption: nothing boots.
func TestWidgetsOff(t *testing.T) {
	h, _ := newWidgetHarness(t, mockstore.DemoWidgets()[1], false)
	h.noWidgets = true
	h.page.rows = map[model.MessageID]*messageRow{}
	h.frames(2)
	r := h.page.rows[2]
	if r == nil || r.widget != nil {
		t.Fatal("a widget's row with widgets off has a widget")
	}
}

// TestRenderWidgetBubbles draws the demo's widget messages in the history,
// light and dark, into WIDGET_BUBBLE_PNG_DIR, to look at: the corpus's tabs
// with the time over its corner, ours with a caption in an outgoing bubble,
// the one the paint limit stops with its badge, the one that did not
// inflate as unsupported media; and the first with widgets off.
func TestRenderWidgetBubbles(t *testing.T) {
	dir := os.Getenv("WIDGET_BUBBLE_PNG_DIR")
	if dir == "" {
		t.Skip("set WIDGET_BUBBLE_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	names := []string{"tabs", "card", "stopped", "broken"}
	for i, w := range mockstore.DemoWidgets() {
		for _, dark := range []bool{false, true} {
			h, _ := newWidgetHarness(t, w, dark)
			h.width = 760
			if w.Widget.HTML != "" {
				v := waitWidget(t, h)
				t.Logf("%s, dark %v: %d×%d CSS px, %d commands, boot %v, stopped %q", names[i], dark, v.shown.width, v.shown.height, len(v.shown.list), v.shown.boot.Round(time.Millisecond), v.shown.stopped)
			}
			name := names[i]
			if dark {
				name += ".dark"
			}
			if err := writePNG(filepath.Join(dir, name+".png"), drawWidgetHistory(t, h)); err != nil {
				t.Fatal(err)
			}
		}
	}
	h, _ := newWidgetHarness(t, mockstore.DemoWidgets()[0], false)
	h.width, h.noWidgets = 760, true
	h.page.rows = map[model.MessageID]*messageRow{}
	if err := writePNG(filepath.Join(dir, "off.png"), drawWidgetHistory(t, h)); err != nil {
		t.Fatal(err)
	}
}

// drawWidgetHistory draws the harness's history headless in its theme.
func drawWidgetHistory(t *testing.T, h *menuHarness) *image.RGBA {
	t.Helper()
	size := image.Pt(h.width, 700)
	h.frames(2)
	win, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Skip("no GPU:", err)
	}
	defer win.Release()
	ops := new(op.Ops)
	gtx := layout.Context{Ops: ops, Now: h.now, Constraints: layout.Exact(size), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
	colors := schemes.SchemeBaselineLight()
	if h.dark {
		colors = schemes.SchemeBaselineDark()
	}
	wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, colors))
	wdk.SetAnimationsEnabled(gtx, false)
	if h.noWidgets {
		withWidgets(gtx, false)
	}
	fillRect(gtx, scheme(gtx).Surface.Color, size)
	h.page.Layout(gtx, model.Chat{ID: 1, Title: "Chat", Kind: model.KindGroup}, localization.For("en"), false)
	if err := win.Frame(ops); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rectangle{Max: size})
	if err := win.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	return img
}
