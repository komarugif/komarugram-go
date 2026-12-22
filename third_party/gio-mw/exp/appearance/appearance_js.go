// SPDX-License-Identifier: Unlicense OR MIT

package appearance

import "syscall/js"

func startPlatform(m *Monitor) func() {
	win := js.Global().Get("window")
	if !win.Truthy() || win.Get("matchMedia").Type() != js.TypeFunction {
		return nil
	}
	query := win.Call("matchMedia", "(prefers-color-scheme: dark)")
	current := func() Scheme {
		if query.Get("matches").Bool() {
			return Dark
		}
		return Light
	}
	m.scheme = current()
	change := js.FuncOf(func(js.Value, []js.Value) any {
		m.set(current())
		return nil
	})
	query.Call("addEventListener", "change", change)
	return func() {
		query.Call("removeEventListener", "change", change)
		change.Release()
	}
}
