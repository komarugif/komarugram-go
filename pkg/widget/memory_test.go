// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// heap is the script's heap now.
func (e *Engine) heap() int {
	n := 0
	e.sync(func() {
		if e.js != nil && !e.dead {
			n, _ = e.js.Memory(e.ctx)
		}
	})
	return n
}

// What a widget holds, its engine's instance and its validator's, as the
// budget counts them (the capacity of their memories, which grow by half
// and never shrink): the widgets of the compat corpus one by one.
// Android measures 6.3 MB a bubble for its engine and validator.
func TestMemoryPerWidget(t *testing.T) {
	files := corpus(t, "compat")
	ctx := context.Background()
	started := time.Now()
	rt, err := NewRuntime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close(ctx)
	t.Logf("engines compiled in %v", time.Since(started).Round(time.Millisecond))

	v, err := rt.NewValidator(ctx, "light", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	validator := rt.Memory()
	validatorHeap, _ := v.js.Memory(ctx)
	v.Close()
	t.Logf("a validator: %.1f MB, a heap of %.1f MB", mb(validator), mb(uint64(validatorHeap)))

	var held, heaps []uint64
	var boots, validators []time.Duration
	for _, f := range files {
		html, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		was := rt.Memory()
		started := time.Now()
		h, err := rt.NewHost(ctx, string(html), DefaultConfig(), nil)
		if err != nil {
			t.Fatal(err)
		}
		validators = append(validators, time.Since(started))
		h.Start()
		if !h.WaitLoaded(time.Minute) || h.Record().Died != "" {
			t.Fatalf("%s: %q", filepath.Base(f), h.Record().Died)
		}
		boots = append(boots, time.Since(started))
		time.Sleep(300 * time.Millisecond) // its timers and frames run
		held = append(held, rt.Memory()-was)
		heaps = append(heaps, uint64(h.engine.heap()))
		h.Close()
		<-h.engine.Done()
		for deadline := time.Now().Add(time.Second); rt.Memory() > was && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
	}
	for _, s := range [][]uint64{held, heaps} {
		slices.Sort(s)
	}
	slices.Sort(boots)
	slices.Sort(validators)
	t.Logf("%d widgets: %.1f–%.1f MB each with its validator; the script's heap %.1f–%.1f MB; booted with the validator in %v at the median (the validator's start %v of it), %v at most",
		len(files), mb(held[0]), mb(held[len(held)-1]), mb(heaps[0]), mb(heaps[len(heaps)-1]),
		boots[len(boots)/2].Round(time.Millisecond), validators[len(validators)/2].Round(time.Millisecond), boots[len(boots)-1].Round(time.Millisecond))
	if most := held[len(held)-1]; most > 20<<20 {
		t.Errorf("a widget holds %.1f MB", mb(most))
	}
}

func mb(n uint64) float64 { return float64(n) / (1 << 20) }

// BenchmarkBoot is what a widget costs to start: its engine, its validator,
// Telegram's DOM from bytecode, and the widget's own HTML and script.
func BenchmarkBoot(b *testing.B) {
	ctx := context.Background()
	rt := testRuntime(b)
	html, err := os.ReadFile(filepath.Join(widgetSandbox(b), "corpus", "compat", "calculator.html"))
	if err != nil {
		b.Fatal(err)
	}
	b.Run("validator", func(b *testing.B) {
		for b.Loop() {
			v, err := rt.NewValidator(ctx, "light", true, nil)
			if err != nil {
				b.Fatal(err)
			}
			v.Close()
		}
	})
	b.Run("widget", func(b *testing.B) {
		for b.Loop() {
			h, err := rt.NewHost(ctx, string(html), DefaultConfig(), nil)
			if err != nil {
				b.Fatal(err)
			}
			h.Start()
			if !h.WaitLoaded(time.Minute) {
				b.Fatal("not loaded")
			}
			h.Close()
			<-h.engine.Done()
		}
	})
}
