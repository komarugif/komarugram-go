// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tetratelabs/wazero/api"
)

// turning is a module whose run(n) adds one up 10*n times, in a loop within a loop
// of n turns. It has a page of memory, and no more, and imports env.now, which it
// calls nowhere.
func turning() []byte {
	section := func(id byte, body ...byte) []byte { return append([]byte{id, byte(len(body))}, body...) }
	code := []byte{1, 3, 0x7f,
		0x03, 0x40, 0x41, 0, 0x21, 2,
		0x03, 0x40, 0x20, 3, 0x41, 1, 0x6a, 0x21, 3, 0x20, 2, 0x41, 1, 0x6a, 0x22, 2, 0x41, 10, 0x49, 0x0d, 0, 0x0b,
		0x20, 1, 0x41, 1, 0x6a, 0x22, 1, 0x20, 0, 0x49, 0x0d, 0, 0x0b,
		0x20, 3, 0x0b}
	out := []byte("\x00asm\x01\x00\x00\x00")
	for _, s := range [][]byte{
		section(1, 2, 0x60, 1, 0x7f, 1, 0x7f, 0x60, 0, 1, 0x7c),
		section(2, 1, 3, 'e', 'n', 'v', 3, 'n', 'o', 'w', 0, 1),
		section(3, 1, 0),
		section(5, 1, 1, 1, 1),
		section(6, 1, 0x7f, 1, 0x41, 7, 0x0b),
		section(7, 1, 3, 'r', 'u', 'n', 0, 1),
		section(10, append([]byte{1, byte(len(code))}, code...)...),
	} {
		out = append(out, s...)
	}
	return out
}

// A module works as it did, and lets Go collect garbage while it is at work, which
// waits for the end of its call otherwise.
func TestYielding(t *testing.T) {
	if !Compiles() {
		t.Skip("the sandbox does not compile here")
	}
	calling, err := Yielding(turning(), "env", "now", 8)
	if err != nil {
		t.Fatal(err)
	}
	growing, err := Yielding(turning(), "", "", 8)
	if err != nil {
		t.Fatal(err)
	}
	const n = 20_000_000
	for _, tc := range []struct {
		name   string
		module []byte
		stops  bool
		visits int64
	}{{"as it was", turning(), false, 0}, {"calling", calling, true, n / 8}, {"growing", growing, true, 0}} {
		ctx := context.Background()
		rt, err := NewRuntime(ctx, Limits{Memory: 1 << 20, Slow: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		defer rt.Close(ctx)
		var visits atomic.Int64
		now := api.GoFunc(func(context.Context, []uint64) { visits.Add(1) })
		if _, err := rt.Wazero().NewHostModuleBuilder("env").NewFunctionBuilder().WithGoFunction(now, nil, []api.ValueType{api.ValueTypeF64}).Export("now").Instantiate(ctx); err != nil {
			t.Fatal(err)
		}
		compiled, err := rt.CompileModule(ctx, tc.module)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		m, err := rt.Open(ctx, compiled)
		if err != nil {
			t.Fatal(err)
		}
		var ended atomic.Bool
		done := make(chan error)
		go func() {
			got, err := m.ExportedFunction("run").Call(ctx, n)
			ended.Store(true)
			if err == nil && got[0] != 10*n {
				err = fmt.Errorf("it came to %d", got[0])
			}
			done <- err
		}()
		collected := 0
		for !ended.Load() {
			if runtime.GC(); !ended.Load() {
				collected++
			}
		}
		if err := <-done; err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		// Some may be done before the call begins.
		if tc.stops != (collected > 20) || visits.Load() != tc.visits {
			t.Errorf("%s: garbage was collected %d times during the call, which visited the host %d times", tc.name, collected, visits.Load())
		}
	}
}

// What is no whole module is refused, wherever it is cut, and so is one without the
// import, or the memory.
func TestYieldingRefuses(t *testing.T) {
	whole := turning()
	for n := range whole {
		if out, err := Yielding(whole[:n], "env", "now", 8); err == nil {
			t.Errorf("cut at %d: %d bytes", n, len(out))
		}
	}
	for i := range whole {
		broken := append([]byte(nil), whole...)
		broken[i] = 0xff
		// Whatever comes of it, it is no panic.
		_, _ = Yielding(broken, "env", "now", 8)
		_, _ = Yielding(broken, "", "", 8)
	}
	memory := []byte{5, 4, 1, 1, 1, 1}
	if _, err := Yielding(bytes.Replace(whole, memory, nil, 1), "", "", 8); err == nil {
		t.Error("a module without memory was taken")
	}
	if _, err := Yielding(whole, "env", "later", 8); err == nil {
		t.Error("an import that is not there was called")
	}
}
