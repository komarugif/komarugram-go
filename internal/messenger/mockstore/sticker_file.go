// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js && !android

package mockstore

import "os"

func demoSticker(name string) ([]byte, error) {
	return os.ReadFile("assets/stickers/" + name)
}
