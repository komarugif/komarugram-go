// SPDX-License-Identifier: Unlicense OR MIT

package program

import (
	"errors"
	"net/url"
	"syscall/js"
)

// OpenURL keeps the messenger tab intact. Never navigate to an arbitrary
// scheme supplied by a message, or interpret it as a path in the page's fs.
func OpenURL(target string) error {
	u, err := url.Parse(target)
	if err != nil || !((u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil ||
		u.Scheme == "mailto" && u.Opaque != "") {
		return errors.New("unsupported external link")
	}
	a := js.Global().Get("document").Call("createElement", "a")
	a.Set("href", target)
	a.Set("rel", "noopener noreferrer")
	if u.Scheme != "mailto" {
		a.Set("target", "_blank")
	}
	a.Call("click")
	return nil
}
