// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"os"
	"path/filepath"
	"runtime"

	"komarugram/internal/messenger/savefile"
)

const browserDownloads = runtime.GOOS == "js"

// exportPath reserves a private staging directory for a browser download.
// The browser decides the final destination and resolves name collisions.
func exportPath(name string) (string, error) {
	if err := os.MkdirAll(os.TempDir(), 0700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "komarugram-export-")
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, savefile.SafeName(name)), nil
}

// finishExport hands off a completed Save As file and returns the name
// for the notification. Only the browser uses private staging directories.
func finishExport(path string, err error) (string, error) {
	if !browserDownloads || path == "" {
		return path, err
	}
	defer func() { _ = os.Remove(filepath.Dir(path)) }()
	defer os.Remove(path)
	name := filepath.Base(path)
	if err == nil {
		err = openLocalFile(path, name)
	}
	return name, err
}

func savePicture(name string, data []byte) (string, error) {
	if browserDownloads {
		path, err := exportPath(name)
		if err != nil {
			return "", err
		}
		return finishExport(path, os.WriteFile(path, data, 0600))
	}
	dir := picturesDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	return path, os.WriteFile(path, data, 0644)
}
