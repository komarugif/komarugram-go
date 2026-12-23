// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"errors"
	"testing"
	"time"

	"komarugram/pkg/sandbox"
)

// A module that only loops:
// (module (memory (export "memory") 1) (func (export "f") (loop br 0))).
var loopModule = []byte{
	0, 97, 115, 109, 1, 0, 0, 0,
	1, 4, 1, 96, 0, 0,
	3, 2, 1, 0,
	5, 3, 1, 0, 1,
	7, 14, 2, 1, 'f', 0, 0, 6, 'm', 'e', 'm', 'o', 'r', 'y', 2, 0,
	10, 9, 1, 7, 0, 3, 64, 12, 0, 11, 11,
}

// An engine that hangs is ended without holding the page, and only it.
func TestEngineHangIsEnded(t *testing.T) {
	module, err := compile(loopModule)
	if err != nil {
		t.Fatal(err)
	}
	hung, err := openWorker(module, engineSlow)
	if err != nil {
		t.Fatal(err)
	}
	other, err := openWorker(module, engineSlow)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close(t.Context())
	hung.slow = time.Second
	if _, err := hung.ExportedFunction("f").Call(t.Context()); !errors.Is(err, sandbox.ErrSlow) {
		t.Fatalf("the loop ended with %v", err)
	}
	if _, err := hung.ExportedFunction("f").Call(t.Context()); !errors.Is(err, sandbox.ErrSlow) {
		t.Fatalf("a call after the engine was ended: %v", err)
	}
	if err := hung.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := other.request("wipe", map[string]any{"at": 0, "length": 0}); err != nil {
		t.Fatalf("the other engine went with it: %v", err)
	}
}

// Toncenter's failures come in Telegram's answers as text.
func TestToncenterAnswerInBrowser(t *testing.T) {
	pending := Request{URL: mainnetToncenter + "/api/v3/pendingTransactions?account=x"}
	none := []byte(`{"error":"emulated traces not found"}`)
	if body, err := toncenterAnswer(pending, none); err != nil || string(body) != `{"transactions":[]}` {
		t.Fatalf("nothing pending: %s, %v", body, err)
	}
	if _, err := toncenterAnswer(Request{URL: mainnetRPC}, none); err == nil {
		t.Fatal("a failure passed for an answer")
	}
	for _, body := range []string{`{"ok":true,"result":[]}`, `{"error":{"code":1}}`, `[]`} {
		if got, err := toncenterAnswer(pending, []byte(body)); err != nil || string(got) != body {
			t.Fatalf("%s became %s, %v", body, got, err)
		}
	}
	if _, err := (MainnetReadProvider{}).Perform(context.Background(), pending); err == nil {
		t.Fatal("a page asked something other than Telegram")
	}
}
