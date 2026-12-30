// SPDX-License-Identifier: Unlicense OR MIT

//go:build !windows && !(darwin && !ios && cgo) && !(((linux && !android) || freebsd || openbsd) && !nox11 && !nogio && cgo)

package miniapp

import (
	"context"
	"image"
)

const embeddedOK = false

func embeddedRuntime() (ok, known bool) { return false, true }

func embeddedRuntimeSearch() {}

func openEmbedded(ctx context.Context, root, url string, parent uintptr, bounds image.Rectangle, onNavigated func(EmbedState)) (embedDriver, error) {
	return nil, ErrNoWebView
}
