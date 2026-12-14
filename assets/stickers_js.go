// SPDX-License-Identifier: Unlicense OR MIT

package assets

import "embed"

// DemoStickers supplies the files missing from the browser's empty filesystem.
//
//go:embed stickers/sample.tgs stickers/circle.webm
var DemoStickers embed.FS
