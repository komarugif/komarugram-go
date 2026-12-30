// SPDX-License-Identifier: Unlicense OR MIT

package shortcuts

import (
	"slices"
	"strings"
	"syscall/js"
)

// Primary is the modifier of the system's own shortcuts, of the system the
// browser runs on.
var Primary = primaryOfPage()

func primaryOfPage() Modifiers {
	if nav := js.Global().Get("navigator"); nav.Truthy() {
		if p := nav.Get("platform"); p.Truthy() {
			platform := strings.ToLower(p.String())
			if slices.ContainsFunc([]string{"mac", "iphone", "ipad", "ipod"}, func(apple string) bool { return strings.HasPrefix(platform, apple) }) {
				return ModCommand
			}
		}
	}
	return ModCtrl
}
