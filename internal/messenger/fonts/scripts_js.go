// SPDX-License-Identifier: Unlicense OR MIT

package fonts

import (
	"os"
	"path/filepath"
	"syscall/js"

	"komarugram/internal/messenger/scriptfonts"
)

// newScripts returns the loader of the fonts a page has not: it sees none
// of the system's.
func newScripts() scriptLoader {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil
	}
	l := scriptfonts.New(scriptfonts.Catalog(), filepath.Join(cache, "komarugram-go", "fonts"), scriptsChanged)
	// The page's own function, for as long as the page.
	if js.Global().Get("addEventListener").Type() == js.TypeFunction {
		js.Global().Call("addEventListener", "online", js.FuncOf(func(js.Value, []js.Value) any {
			l.Retry()
			return nil
		}))
	}
	return l
}

// languages are the browser's, the one the user prefers first.
func languages() []string {
	list := js.Global().Get("navigator").Get("languages")
	if list.Type() != js.TypeObject {
		return nil
	}
	out := make([]string, list.Length())
	for i := range out {
		out[i] = list.Index(i).String()
	}
	return out
}
