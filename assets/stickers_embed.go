// SPDX-License-Identifier: Unlicense OR MIT

//go:build js || android

package assets

import "embed"

// DemoStickers supplies the files a browser's empty filesystem and an
// Android app's own directory lack.
//
//go:embed stickers/sample.tgs stickers/circle.webm
var DemoStickers embed.FS
