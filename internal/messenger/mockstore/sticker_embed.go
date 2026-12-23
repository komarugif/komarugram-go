// SPDX-License-Identifier: Unlicense OR MIT

//go:build js || android

package mockstore

import "komarugram/assets"

func demoSticker(name string) ([]byte, error) {
	return assets.DemoStickers.ReadFile("stickers/" + name)
}
