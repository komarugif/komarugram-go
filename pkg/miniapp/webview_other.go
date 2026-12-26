// SPDX-License-Identifier: Unlicense OR MIT

//go:build !android

package miniapp

import "context"

// systemWebView is the browser of Android, which has no others to choose.
func systemWebView() browser { return browser{} }

// SetHostView tells the view the client draws in, for Android's pages to lie
// over it.
func SetHostView(uintptr) {}

func launchWebView(context.Context, string, string, bool, bool) (*Bridge, error) {
	return nil, ErrNotBrowser
}

func tidyProfiles(string) {}
