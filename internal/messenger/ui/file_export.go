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

// stagedSaves says that a file saved where the user chose is written to a
// private staging directory (exportPath) first: neither a browser nor Android
// tells the path of that place.
const stagedSaves = browserDownloads || runtime.GOOS == "android"

// finishExport hands off a completed Save As file and returns the name
// for the notification. Only the browser and Android use private staging
// directories.
func finishExport(path string, err error) (string, error) {
	if !stagedSaves || path == "" {
		return path, err
	}
	defer func() { _ = os.Remove(filepath.Dir(path)) }()
	defer os.Remove(path)
	return handOffExport(path, err)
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
