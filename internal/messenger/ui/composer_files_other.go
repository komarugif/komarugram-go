// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js && !android

package ui

import "context"

// chooseCopies is the chooser of a browser's page (composer_files_js.go) and
// of Android (files_android.go); elsewhere the system's own gives the files.
func chooseCopies(ctx context.Context, filter *fileFilter, several bool) fileChoice {
	return fileChoice{err: errNoChooser}
}
