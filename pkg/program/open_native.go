// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js && !android

package program

import "runtime"

// OpenURL asks the desktop to open a link or local path with its default handler.
func OpenURL(target string) error {
	switch runtime.GOOS {
	case "darwin", "haiku":
		return Command("open", target).Run()
	case "windows":
		return Command("rundll32", "url.dll,FileProtocolHandler", target).Run()
	default:
		return Command("xdg-open", target).Run()
	}
}
