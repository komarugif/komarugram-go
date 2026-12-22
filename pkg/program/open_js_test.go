// SPDX-License-Identifier: Unlicense OR MIT

package program

import (
	"syscall/js"
	"testing"
)

func TestOpenURL(t *testing.T) {
	for _, target := range []string{"javascript:alert(1)", "data:text/html,test", "file:///tmp/x", "/home/web/session.json", "https://user@example.com", "https://", "mailto:"} {
		if OpenURL(target) == nil {
			t.Errorf("accepted %q", target)
		}
	}
	// The Node test runner has no DOM. Supply only the anchor API.
	g := js.Global()
	if g.Get("document").Truthy() {
		return
	}
	var clicked js.Value
	click := js.FuncOf(func(this js.Value, _ []js.Value) any { clicked = this; return nil })
	defer click.Release()
	create := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if args[0].String() != "a" {
			t.Error("expected an anchor")
		}
		return map[string]any{"click": click}
	})
	defer create.Release()
	g.Set("document", map[string]any{"createElement": create})
	defer g.Delete("document")
	for _, target := range []string{"https://example.com/?a=1&b=2", "http://example.com", "mailto:test@example.com"} {
		if err := OpenURL(target); err != nil {
			t.Fatal(err)
		}
		if clicked.Get("href").String() != target || clicked.Get("rel").String() != "noopener noreferrer" ||
			(clicked.Get("target").String() == "_blank") != (target[:4] == "http") {
			t.Errorf("wrong navigation for %q", target)
		}
	}
}
