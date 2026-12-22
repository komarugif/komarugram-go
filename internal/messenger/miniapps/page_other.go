// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package miniapps

import (
	"errors"

	"komarugram/pkg/miniapp"
)

const (
	// inPage is set where the client is a page itself; see page_js.go.
	inPage   = false
	platform = "tdesktop"
)

func openInPage(string, miniapp.Params, Launch) (App, error) {
	return nil, errors.New("not in a browser's page")
}
