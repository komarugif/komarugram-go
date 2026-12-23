// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"encoding/binary"
	"testing"
	"time"

	"komarugram/internal/messenger/wasmmodule"
)

// slowHost answers after a while, as Telegram and a database do, and counts
// what it was asked.
type slowHost struct {
	fixtureProvider
	mapSecrets
	mapJournal
	stores int
}

func (h *slowHost) Perform(ctx context.Context, request Request) ([]byte, error) {
	time.Sleep(20 * time.Millisecond)
	return h.fixtureProvider.Perform(ctx, request)
}

func (h *slowHost) Store(ref string, secret []byte, requirePresence bool) error {
	time.Sleep(20 * time.Millisecond)
	h.stores++
	return h.mapSecrets.Store(ref, secret, requirePresence)
}

// The host is asked for each thing once and may take its time, though in a
// browser the engine's call is made again after each answer.
func TestEngineAsksTheHostOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the wallet engine module")
	}
	ctx := t.Context()
	h := &slowHost{mapSecrets: mapSecrets{values: map[string][]byte{}}, mapJournal: mapJournal{values: map[string]JournalRecord{}}}
	engine, err := NewEngine(ctx, Host{Provider: h, Secrets: h, Journal: &h.mapJournal})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close(ctx)
	kept, phrase, err := engine.CreateWallet(ctx, "once")
	if err != nil {
		t.Fatal(err)
	}
	if h.stores != 1 {
		t.Fatalf("the secret was stored %d times", h.stores)
	}
	// What the engine answered with does not stay in its buffer.
	ptr, err := engine.scratch()
	if err != nil {
		t.Fatal(err)
	}
	left, ok := engine.module.Memory().Read(ptr, uint32(4+len(phrase)))
	if !ok {
		t.Fatal("the scratch buffer cannot be read")
	}
	for _, b := range left {
		if b != 0 {
			t.Fatal("the scratch buffer was not wiped")
		}
	}
	if err := engine.OpenClient(ctx, kept); err != nil {
		t.Fatal(err)
	}
	if err := engine.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if len(h.calls) != 2 {
		t.Fatalf("provider requests: %v", h.calls)
	}
}

// web/wallet-worker.js makes a call again in a new instance with the memory
// of before it, which is the whole state only while the one global that
// changes is the stack pointer. A new build of the module has to keep to it.
func TestEngineModuleCanRunAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the wallet engine module")
	}
	t.Setenv(wasmmodule.GramWallet.Env, "")
	code, err := wasmmodule.GramWallet.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	next := func(b []byte) (uint64, []byte) {
		v, n := binary.Uvarint(b)
		if n <= 0 {
			t.Fatal("the module cannot be read")
		}
		return v, b[n:]
	}
	const i32, i32Const, globalSection = 0x7f, 0x41, 6
	for rest := code[8:]; len(rest) > 0; {
		id := rest[0]
		size, body := next(rest[1:])
		rest = body[size:]
		if id != globalSection {
			continue
		}
		count, globals := next(body[:size])
		mutable := 0
		for range count {
			if globals[0] != i32 || globals[2] != i32Const {
				t.Fatal("a global is not a plain number")
			}
			mutable += int(globals[1])
			_, globals = next(globals[3:])
			globals = globals[1:] // The end of the expression.
		}
		if mutable != 1 {
			t.Fatalf("%d globals change", mutable)
		}
		return
	}
	t.Fatal("the module has no globals")
}
