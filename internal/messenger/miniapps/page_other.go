// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package miniapps

import (
	"errors"
	"runtime"

	"komarugram/pkg/miniapp"
)

// inPage is set where the client is a page itself; see page_js.go.
const inPage = false

// platform tells desktop from mobile, by Telegram's own names.
var platform = func() string {
	if runtime.GOOS == "android" {
		return "android"
	}
	return "tdesktop"
}()

func openInPage(string, miniapp.Params, Launch) (App, error) {
	return nil, errors.New("not in a browser's page")
}
