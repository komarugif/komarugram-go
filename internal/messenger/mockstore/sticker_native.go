// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package mockstore

import "os"

func demoSticker(name string) ([]byte, error) {
	return os.ReadFile("assets/stickers/" + name)
}
