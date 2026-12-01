// SPDX-License-Identifier: Unlicense OR MIT

package litehtml

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var shared struct {
	sync.Once
	runtime *Runtime
	err     error
}

// newTestRenderer starts a renderer of a runtime the tests share: the
// module compiles once for them all.
func newTestRenderer(t testing.TB, b Backend) *Renderer {
	t.Helper()
	ctx := context.Background()
	shared.Do(func() { shared.runtime, shared.err = NewRuntime(ctx, DefaultLimits) })
	if shared.err != nil {
		t.Fatal(shared.err)
	}
	r, err := shared.runtime.NewRenderer(ctx, b, 300, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close(ctx) })
	return r
}

// stubBackend measures as twidget's core_tests do: a font's metrics in
// proportion to its size, 8 px for every byte of a text.
type stubBackend struct {
	fonts    int
	canvases map[int][][]CanvasOp
	panicOn  string
}

func (b *stubBackend) CreateFont(families string, size float32, weight int, italic bool, features string) (int, FontMetrics) {
	if b.panicOn == "font" {
		panic("a broken backend")
	}
	b.fonts++
	return b.fonts, FontMetrics{Ascent: size * 0.8, Descent: size * 0.2, Height: size * 1.2, XHeight: size * 0.5, ZeroWidth: 8}
}
func (b *stubBackend) DeleteFont(int) {}
func (b *stubBackend) TextWidth(font int, text string) float32 {
	if b.panicOn == "width" {
		panic("a broken backend")
	}
	return 8 * float32(len(text))
}
func (b *stubBackend) LoadImage(id int, url string) (float32, float32, bool) { return 0, 0, false }
func (b *stubBackend) CanvasRun(id, w, h int, ops []CanvasOp) {
	if b.canvases == nil {
		b.canvases = map[int][][]CanvasOp{}
	}
	b.canvases[id] = append(b.canvases[id], ops)
}
func (b *stubBackend) CanvasRead(id, x, y, w, h int, rgba []byte) bool { return false }
func (b *stubBackend) CanvasRelease(int)                               {}

// replay gives a renderer the messages of an ops log, as widget-sandbox's
// sandbox-node.ts --ops-file writes one, and answers what it sent back.
func replay(t testing.TB, r *Renderer, log []byte) []Message {
	t.Helper()
	var msgs []json.RawMessage
	if err := json.Unmarshal(log, &msgs); err != nil {
		t.Fatal(err)
	}
	var out []Message
	for _, m := range msgs {
		got, err := r.Receive(context.Background(), m)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, got...)
	}
	return out
}

func readTrivial(t testing.TB) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/trivial.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The trivial document is laid out at its size, and painted as its box and
// its text.
func TestTrivialDocument(t *testing.T) {
	r := newTestRenderer(t, &stubBackend{})
	ctx := context.Background()
	started := time.Now()
	out := replay(t, r, readTrivial(t))
	list, err := r.Paint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("laid out and painted in %v: %d commands", time.Since(started), len(list))
	var size *Size
	for _, m := range out {
		if m.Size != nil {
			size = m.Size
		}
	}
	// A line of 16 px text and 8 px of padding above and below.
	if size == nil || size.Width != 300 || !(size.Height > 32 && size.Height < 40) {
		t.Fatalf("size %+v, want 300 wide and a line high", size)
	}
	var box, text bool
	for _, c := range list {
		switch c.Kind {
		case FillRect:
			box = box || c.Color == (Color{0x33, 0x90, 0xec, 0xff}) && c.Rect.W == 224 && c.Radii != nil && c.Radii[0] == 12
		case Text:
			text = text || strings.Contains(c.Text, "Hello") && c.Color == (Color{0xff, 0xff, 0xff, 0xff})
		}
	}
	if !box || !text {
		t.Fatalf("no box or no text in %+v", list)
	}
	if w, h, err := r.Size(ctx); err != nil || w != 300 || float64(h) != size.InnerHeight {
		t.Fatalf("Size: %d × %d, %v", w, h, err)
	}
}

// The ops logs of a corpus (KOMARUGRAM_WIDGET_OPS, a directory of the
// .ops.json widget-sandbox's harness writes) lay out and paint, each in a
// renderer of its own, with every answer passing the checks.
func TestOpsLogs(t *testing.T) {
	dir := os.Getenv("KOMARUGRAM_WIDGET_OPS")
	if dir == "" {
		t.Skip("KOMARUGRAM_WIDGET_OPS names no directory of ops logs")
	}
	logs, err := filepath.Glob(filepath.Join(dir, "*.ops.json"))
	if err != nil || len(logs) == 0 {
		t.Fatalf("no ops logs in %s: %v", dir, err)
	}
	for _, path := range logs {
		t.Run(filepath.Base(path), func(t *testing.T) {
			log, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			r := newTestRenderer(t, &stubBackend{})
			replay(t, r, log)
			list, err := r.Paint(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(list) == 0 {
				t.Fatal("nothing painted")
			}
			if _, err := r.SelectableText(context.Background()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A layout query of the script's is answered from the document laid out.
func TestQuery(t *testing.T) {
	r := newTestRenderer(t, &stubBackend{})
	replay(t, r, readTrivial(t))
	out, err := r.Receive(context.Background(), []byte(`{"type":"query","qid":7,"query":{"q":"rect","id":10}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].Type != "result" {
		t.Fatalf("answered %+v", out)
	}
	var res struct {
		QID    int `json:"qid"`
		Result struct{ Width, Height float64 }
	}
	if err := json.Unmarshal(out[0].Raw, &res); err != nil || res.QID != 7 || res.Result.Width != 224 || !(res.Result.Height > 32 && res.Result.Height < 40) {
		t.Fatalf("result %s: %+v, %v", out[0].Raw, res, err)
	}
}

// A finger's press on the widget is claimed or left to the bubble by the
// gesture policy, and its tap reaches the widget as events.
func TestPress(t *testing.T) {
	r := newTestRenderer(t, &stubBackend{})
	ctx := context.Background()
	replay(t, r, readTrivial(t))
	if _, err := r.Receive(ctx, []byte(`{"type":"listen","types":["pointerdown","pointerup","click"]}`)); err != nil {
		t.Fatal(err)
	}
	var got []Message
	for _, a := range []PointerAction{PointerDown, PointerUp} {
		out, err := r.Pointer(ctx, a, 20, 10, 1, true, false, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, out...)
	}
	tick, err := r.Tick(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, tick...)
	var gesture bool
	events := map[string]bool{}
	for _, m := range got {
		gesture = gesture || m.Gesture != nil
		if m.Type == "event" {
			var e struct{ Ev struct{ Type string } }
			json.Unmarshal(m.Raw, &e)
			events[e.Ev.Type] = true
		}
	}
	if !gesture || !events["pointerdown"] || !events["click"] {
		t.Fatalf("a press gave %+v", got)
	}
}

// A canvas's drawing reaches the backend as checked steps.
func TestCanvas(t *testing.T) {
	b := &stubBackend{}
	r := newTestRenderer(t, b)
	replay(t, r, readTrivial(t))
	_, err := r.Receive(context.Background(), []byte(`{"type":"ops","ops":[
		{"op":"el","id":30,"tag":"canvas","attrs":[["width","40"],["height","20"]]},
		{"op":"ins","parent":4,"id":30,"before":null},
		{"op":"canvas","id":30,"cmds":[["s","fillStyle","#ff0000"],["c","fillRect",0,0,10,10]]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Paint(context.Background()); err != nil {
		t.Fatal(err)
	}
	batches := b.canvases[30]
	var fill bool
	for _, ops := range batches {
		for _, op := range ops {
			fill = fill || op.Kind == CanvasFill && op.Paint.Color == (Color{0xff, 0, 0, 0xff}) && len(op.Path.Ops) > 0
		}
	}
	if !fill {
		t.Fatalf("no red fill in %+v", batches)
	}
}

// A panic of the backend ends its renderer, and only it.
func TestBackendPanic(t *testing.T) {
	r := newTestRenderer(t, &stubBackend{panicOn: "width"})
	ctx := context.Background()
	var msgs []json.RawMessage
	json.Unmarshal(readTrivial(t), &msgs)
	_, err := r.Receive(ctx, msgs[0])
	if !errors.Is(err, ErrCrashed) {
		t.Fatalf("err %v, want ErrCrashed", err)
	}
	if _, err := r.Paint(ctx); !errors.Is(err, ErrCrashed) {
		t.Fatalf("after the panic: %v", err)
	}
	other := newTestRenderer(t, &stubBackend{})
	replay(t, other, readTrivial(t))
	if _, err := other.Paint(ctx); err != nil {
		t.Fatal(err)
	}
}

// What a broken renderer would answer is refused.
func TestDisplayListChecks(t *testing.T) {
	known := knownRefs{fonts: map[int]bool{1: true}}
	for _, tc := range []struct{ name, list string }{
		{"a pop without its push", `[{"k":10}]`},
		{"a push without its pop", `[{"k":9,"r":[0,0,1,1]}]`},
		{"pops crossed", `[{"k":9,"r":[0,0,1,1]},{"k":12,"r":[0,0,1,1],"m":[1,0,0,1,0,0],"o":1},{"k":10},{"k":13}]`},
		{"a coordinate too far", `[{"k":0,"r":[1e30,0,1,1],"c":1}]`},
		{"a short rectangle", `[{"k":0,"r":[0,0,1],"c":1}]`},
		{"a path's points short", `[{"k":11,"p":{"o":[0,1],"v":[0,0,1]}}]`},
		{"a path step unknown", `[{"k":11,"p":{"o":[9],"v":[]}}]`},
		{"a stop too far", `[{"k":6,"r":[0,0,1,1],"a":[0,0,1,1],"s":[1e30,0]}]`},
		{"a colour past 32 bits", `[{"k":0,"r":[0,0,1,1],"c":4294967296}]`},
		{"an opacity past 1", `[{"k":12,"r":[0,0,1,1],"m":[1,0,0,1,0,0],"o":2},{"k":13}]`},
		{"no such command", `[{"k":99}]`},
		{"too deep", `[` + strings.Repeat(`{"k":9,"r":[0,0,1,1]},`, MaxNesting+1) + strings.Repeat(`{"k":10},`, MaxNesting) + `{"k":10}]`},
	} {
		if _, err := decodeDisplayList([]byte(tc.list), known); err == nil {
			t.Errorf("%s: no error", tc.name)
		}
	}
	list, err := decodeDisplayList([]byte(`[{"k":4,"c":4278190080,"f":1,"x":1,"y":2,"t":"kept"},{"k":4,"c":0,"f":2,"x":1,"y":2,"t":"no font"},{"k":5,"r":[0,0,1,1],"i":3}]`), known)
	if err != nil || len(list) != 1 || list[0].Text != "kept" {
		t.Fatalf("%+v, %v: want the text in the font made, the others left out", list, err)
	}
}

type knownRefs struct{ fonts, images, canvases map[int]bool }

func (k knownRefs) font(id int) bool   { return k.fonts[id] }
func (k knownRefs) image(id int) bool  { return k.images[id] }
func (k knownRefs) canvas(id int) bool { return k.canvases[id] }
