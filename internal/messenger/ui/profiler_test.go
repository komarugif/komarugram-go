package ui

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"komarugram/internal/diagnostics"
	"komarugram/internal/messenger/historylog"
	"komarugram/internal/messenger/localization"

	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// profilerWith is the profiler of a recorder with a frame, a history, an
// event and a line of the journal.
func profilerWith(t *testing.T) *profiler {
	t.Helper()
	r := diagnostics.EnableSampled(profilerSamples())
	t.Cleanup(r.Close)
	r.RecordFrame(diagnostics.Frame{At: time.Now(), Window: "demo", Total: 20 * time.Millisecond, Layout: 18 * time.Millisecond, Phases: []diagnostics.Phase{{Name: "history.rich-text", Duration: 10 * time.Millisecond, Calls: 8}}})
	r.History(diagnostics.History{Window: "demo", Chat: 1, Messages: 300, Visible: 8, Restore: "linear-id-anchor", RestoreScanned: 290, Above: 120, Below: 4000, Reserve: 4100, ReserveTaken: true, Leaps: 3})
	r.Event("demo", "history.restore", "anchor:290", time.Millisecond, 290)
	r.SetGPU(profilerGPU)
	p := ProfilerSpec(r, t.TempDir(), localization.For("ru")).Build(nil).(*profiler)
	t.Cleanup(p.Close)
	historylog.Printf("leap chat=1 to 500: 600 messages, 200..800")
	return p
}

// profilerSamples makes the memory samples of profilerWith's recorder: a
// process of its own, not the test's, so that the tab draws the same in
// every run. Each second it allocates 3 MiB more, and a GC comes every
// fourth.
func profilerSamples() func() diagnostics.Memory {
	var n uint64
	return func() diagnostics.Memory {
		n++
		const mib = 1 << 20
		return diagnostics.Memory{At: time.Now(), HeapAlloc: 96 * mib, HeapInuse: 104 * mib, HeapIdle: 40 * mib, HeapReleased: 24 * mib,
			HeapObjects: 812_000, TotalAlloc: 2048*mib + n*3*mib, Sys: 212 * mib, StackInuse: 3 * mib, NextGC: 160 * mib,
			PauseTotal: 18_000_000 + n/4*250_000, GC: 40 + uint32(n/4), Goroutines: 86}
	}
}

// profilerGPU is what the recorder of profilerWith tells of the GPU.
const profilerGPU = "Mesa Intel(R) Graphics (ADL GT2), OpenGL ES 3.2 Mesa 26.1.6"

// profilerFrame draws a frame of the profiler at 1150 by 860.
func profilerFrame(p *profiler, gtx layout.Context) {
	wdk.InitMaterialThemeInContext(gtx, p.Theme(gtx))
	p.next = time.Time{}
	p.Update(gtx)
	p.Layout(gtx)
}

// Every tab of the profiler shows what the recorder has, the journal the
// lines of the history's journal, which it keeps while it is open.
// The tab of frames names the GPU windows are drawn with, as the snapshot
// of the recorder has it.
func TestProfilerGPU(t *testing.T) {
	p := profilerWith(t)
	gtx := layout.Context{Ops: new(op.Ops), Now: time.Now(), Constraints: layout.Exact(image.Pt(1150, 860)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
	profilerFrame(p, gtx)
	for _, r := range p.rows {
		if strings.Contains(r.text, profilerGPU) {
			return
		}
	}
	t.Fatalf("no %q in the tab of frames", profilerGPU)
}

func TestProfilerTabs(t *testing.T) {
	p := profilerWith(t)
	if !historylog.On() {
		t.Fatal("the profiler open, the journal is not kept")
	}
	want := map[profilerTab]string{profilerFrames: "FPS", profilerMemory: "", profilerRPC: "in flight", profilerHistory: "above 120", profilerJournal: "leap chat=1 to 500"}
	for tab := profilerFrames; tab < profilerTabs; tab++ {
		p.tab = tab
		gtx := layout.Context{Ops: new(op.Ops), Now: time.Now(), Constraints: layout.Exact(image.Pt(1150, 860)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
		profilerFrame(p, gtx)
		if len(p.rows) == 0 {
			t.Fatalf("tab %d is empty", tab)
		}
		var all strings.Builder
		for _, r := range p.rows {
			all.WriteString(r.text + "\n")
		}
		if w := want[tab]; w != "" && !strings.Contains(all.String(), w) {
			t.Fatalf("tab %d lacks %q:\n%s", tab, w, all.String())
		}
	}
	p.Close()
	if historylog.On() {
		t.Fatal("the profiler closed, the journal is still kept")
	}
}

// TestRenderProfiler saves each tab of the profiler, for looking at it:
// PROFILER_PNG_DIR=/tmp/profiler.
func TestRenderProfiler(t *testing.T) { rendering(t, profilerRender) }

func profilerRender(t *testing.T) {
	dir := os.Getenv("PROFILER_PNG_DIR")
	if dir == "" {
		t.Skip("set PROFILER_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := profilerWith(t)
	for i := range 40 {
		historylog.Printf("reserve: chat 1 after %d: 120 rows of 600 kept (120 heights, 118 profiles), up to message %d", 1000+i*20, 1120+i*20)
	}
	for tab := profilerFrames; tab < profilerTabs; tab++ {
		p.tab = tab
		renderFrames(t, image.Pt(1150, 860), filepath.Join(dir, fmt.Sprintf("tab-%d.png", tab)), func(gtx layout.Context) {
			gtx.Metric = unit.Metric{PxPerDp: 1, PxPerSp: 1}
			profilerFrame(p, gtx)
		})
	}
}
