// SPDX-License-Identifier: Unlicense OR MIT

//go:build !darwin || ios || !cgo

package miniapp

import "context"

func webKitAvailable() bool { return false }

func launchWebKit(context.Context, string, string, bool, Page, bool) (*Bridge, error) {
	return nil, ErrNotBrowser
}
