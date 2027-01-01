// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package sandbox

import (
	"context"
	"testing"
	"time"

	"github.com/tetratelabs/wazero/api"
)

// turning is a module whose run(n) adds one up 10*n times, in a loop within a loop
// of n turns, and which imports env.now, and calls it nowhere.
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
		section(6, 1, 0x7f, 1, 0x41, 7, 0x0b),
		section(7, 1, 3, 'r', 'u', 'n', 0, 1),
		section(10, append([]byte{1, byte(len(code))}, code...)...),
	} {
		out = append(out, s...)
	}
	return out
}

// A module works as it did, and comes back to the host as often as it is told to
// from its outer loop: the inner one is left alone.
func TestYielding(t *testing.T) {
	module, err := Yielding(turning(), "env", "now", 8)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		module []byte
		visits int
	}{{"as it was", turning(), 0}, {"yielding", module, 1000 / 8}} {
		ctx := context.Background()
		rt, err := NewRuntime(ctx, Limits{Memory: 1 << 20, Slow: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		defer rt.Close(ctx)
		visits := 0
		_, err = rt.Wazero().NewHostModuleBuilder("env").NewFunctionBuilder().WithGoFunction(api.GoFunc(func(context.Context, []uint64) { visits++ }), nil, []api.ValueType{api.ValueTypeF64}).Export("now").Instantiate(ctx)
		if err != nil {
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
		got, err := m.ExportedFunction("run").Call(ctx, 1000)
		if err != nil || got[0] != 10000 || visits != tc.visits {
			t.Errorf("%s: %v with %d visits, not %d (%v)", tc.name, got, visits, tc.visits, err)
		}
	}
}

// What is no whole module is refused, wherever it is cut, and so is one with no
// such import.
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
	}
	if _, err := Yielding(whole, "env", "later", 8); err == nil {
		t.Error("an import that is not there was called")
	}
}
