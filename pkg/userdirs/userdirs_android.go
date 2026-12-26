// SPDX-License-Identifier: Unlicense OR MIT

package userdirs

import (
	"path/filepath"
	"sync"

	"komarugram/pkg/intent"
)

// The home directory of an app is its own, which nobody else sees: the
// directories are those Android names (intent.Folder), and those in the home
// directory only where it names none.
func downloads() string { return folder("Download") }

func pictures() string { return folder("Pictures") }

var folders sync.Map

// folder keeps what Android told: it is asked for from frames.
func folder(kind string) string {
	if dir, ok := folders.Load(kind); ok {
		return dir.(string)
	}
	dir := intent.Folder(kind)
	if dir != "" {
		folders.Store(kind, dir)
	}
	return dir
}

func desktop(home string) string { return filepath.Join(home, "Desktop") }

func safeRoot(home string) string { return home }
