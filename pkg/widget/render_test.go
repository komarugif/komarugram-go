// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"komarugram/pkg/litehtml"
)

var renderers struct {
	sync.Once
	rt  *litehtml.Runtime
	err error
}

// testRenderer is a renderer of pkg/litehtml, of a runtime the tests share.
func testRenderer(t testing.TB) *litehtml.Renderer {
	t.Helper()
	ctx := context.Background()
	renderers.Do(func() { renderers.rt, renderers.err = litehtml.NewRuntime(ctx, litehtml.DefaultLimits) })
	if renderers.err != nil {
		t.Fatal(renderers.err)
	}
	r, err := renderers.rt.NewRenderer(ctx, fixedBackend{sizes: &sync.Map{}}, 400, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close(ctx) })
	return r
}

// fixedBackend measures as twidget's core tests do: a font's metrics in
// proportion to its size, half of it for each character.
type fixedBackend struct{ sizes *sync.Map }

var testFonts struct {
	sync.Mutex
	next int
}

func (b fixedBackend) CreateFont(families string, size float32, weight int, italic bool, features string) (int, litehtml.FontMetrics) {
	testFonts.Lock()
	testFonts.next++
	id := testFonts.next
	testFonts.Unlock()
	b.sizes.Store(id, size)
	return id, litehtml.FontMetrics{Ascent: size * 0.8, Descent: size * 0.2, Height: size * 1.2, XHeight: size * 0.5, ZeroWidth: size * 0.55}
}
func (b fixedBackend) DeleteFont(id int) { b.sizes.Delete(id) }
func (b fixedBackend) TextWidth(id int, text string) float32 {
	size, _ := b.sizes.Load(id)
	s, _ := size.(float32)
	return 0.5 * s * float32(len([]rune(text)))
}
func (fixedBackend) LoadImage(int, string) (float32, float32, bool)  { return 0, 0, false }
func (fixedBackend) CanvasRun(int, int, int, []litehtml.CanvasOp)    {}
func (fixedBackend) CanvasRead(int, int, int, int, int, []byte) bool { return false }
func (fixedBackend) CanvasRelease(int)                               {}

// rendered runs a widget as run does, laid out by twidget, and paints it
// once the widget is stopped.
func rendered(t *testing.T, file string) (Record, litehtml.DisplayList) {
	t.Helper()
	html, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	r := testRenderer(t)
	h, err := testRuntime(t).NewHost(context.Background(), string(html), DefaultConfig(), litehtml.NewLayout(context.Background(), r))
	if err != nil {
		t.Fatal(err)
	}
	h.Start()
	if !h.WaitLoaded(60 * time.Second) {
		h.Close()
		t.Fatal("not loaded in a minute")
	}
	time.Sleep(1500 * time.Millisecond)
	// What the widget did, before Close makes it "terminated".
	rec := h.Record()
	h.Close()
	<-h.Engine().Done()
	list, err := r.Paint(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rec, list
}

// Every widget of the compat corpus is laid out by twidget from what its
// script made and the validator passed, its script's layout queries are
// answered by the renderer, and it is painted: step 3's end
// (docs/HTML_WIDGETS.md).
func TestCompatCorpusRendered(t *testing.T) {
	files := corpus(t, "compat")
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			t.Parallel()
			r, list := rendered(t, f)
			if !r.Loaded || r.Died != "" {
				t.Errorf("loaded %v, died %q", r.Loaded, r.Died)
			}
			for _, l := range r.Logs {
				if l.Level == "error" {
					t.Errorf("%s", short(l.Text, 300))
				}
			}
			for _, d := range r.Diags {
				if d.Kind == "renderer-error" || d.Kind == "renderer-violation" {
					t.Errorf("%s: %s", d.Kind, short(d.Detail, 300))
				}
			}
			if len(list) == 0 || r.Height < minHeight {
				t.Errorf("%d commands painted, %v px high", len(list), r.Height)
			}
			t.Logf("%d batches, %d queries, %d messages to the renderer; %v px high, %d commands", len(r.Ops), len(r.Queries), r.Rendered, r.Height, len(list))
		})
	}
}

// A renderer that fails stops its widget, and the widget's queries are
// answered as a dead renderer's.
func TestRendererFails(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles the renderer, 2 s: run without -short")
	}
	r := testRenderer(t)
	r.Close(context.Background())
	h, err := testRuntime(t).NewHost(context.Background(), `<div id=a>x</div><script>document.getElementById('a').getBoundingClientRect()</script>`,
		DefaultConfig(), litehtml.NewLayout(context.Background(), r))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Start()
	if !h.Wait(30*time.Second, func(r *Record) bool { return r.Died != "" }) {
		t.Fatal("the widget runs on without its renderer")
	}
	rec := h.Record()
	if !rec.HasDiag("renderer-error") {
		t.Fatalf("died %q without the renderer's error: %+v", rec.Died, rec.Diags)
	}
}
