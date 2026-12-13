// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package ui

import "context"

// choosePageFiles is the chooser of a browser's page (composer_files_js.go);
// elsewhere the system's own is used.
func choosePageFiles(ctx context.Context, filter *fileFilter, several bool) fileChoice {
	return fileChoice{err: errNoChooser}
}
