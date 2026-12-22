// SPDX-License-Identifier: Unlicense OR MIT

package diskspace

import (
	"os"
	"syscall/js"
)

// Volume waits for the browser's answer, so it must not be called from inside
// a JavaScript callback, where nothing would answer it. Without a disk of the
// page's (web/store.js) it tells nothing: the memory has no quota.
func Volume(string) (string, int64, int64) {
	storage := js.Global().Get("navigator").Get("storage")
	if os.Getenv("KOMARUGRAM_STORE") != "disk" || !storage.Truthy() {
		return "", 0, 0
	}
	answer := make(chan js.Value, 1)
	done := js.FuncOf(func(_ js.Value, args []js.Value) any {
		answer <- args[0]
		return nil
	})
	defer done.Release()
	refused := js.FuncOf(func(js.Value, []js.Value) any {
		answer <- js.Undefined()
		return nil
	})
	defer refused.Release()
	storage.Call("estimate").Call("then", done, refused)
	estimate := <-answer
	if estimate.IsUndefined() {
		return "", 0, 0
	}
	quota, usage := int64(estimate.Get("quota").Float()), int64(estimate.Get("usage").Float())
	return "browser", quota, max(0, quota-usage)
}

func Allocated(_ string, info os.FileInfo) (int64, bool) { return info.Size(), true }
