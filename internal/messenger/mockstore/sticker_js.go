// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import "komarugram/assets"

func demoSticker(name string) ([]byte, error) {
	return assets.DemoStickers.ReadFile("stickers/" + name)
}
