// SPDX-License-Identifier: Unlicense OR MIT

// Package webrelay routes public downloads through the browser client's server.
package webrelay

import (
	"runtime"
	"strings"
)

// Address leaves desktop URLs alone. In a browser fetch resolves the
// relative path beside the page, including when served in a subdirectory.
func Address(url string) string {
	if runtime.GOOS == "js" {
		if file, ok := strings.CutPrefix(url, "https://"); ok {
			return "relay/" + file
		}
	}
	return url
}
