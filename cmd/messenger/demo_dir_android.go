// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"bytes"
	"os"
	"path/filepath"
)

// demoDirPath is the directory -demo-dir names, a relative one from the app's
// directory of the shared storage: adb writes there, the app reads it without
// a permission, and its whole path would not fit the system property the
// demo's arguments come from (demoArgs).
func demoDirPath(dir string) string {
	if filepath.IsAbs(dir) {
		return dir
	}
	// An app's process is named as its package.
	name, err := os.ReadFile("/proc/self/cmdline")
	if err != nil {
		return dir
	}
	name, _, _ = bytes.Cut(name, []byte{0})
	name, _, _ = bytes.Cut(name, []byte{':'})
	return filepath.Join("/sdcard/Android/data", string(name), "files", dir)
}
