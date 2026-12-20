// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// The lease spans startup and shutdown as well as the browser's lifetime.
var profilesMu sync.Mutex
var activeProfiles = map[string]int{}

func (p Profile) acquire(tmp string) (string, bool, func(), error) {
	profilesMu.Lock()
	defer profilesMu.Unlock()
	dir, ephemeral, err := p.resolve(tmp)
	if err != nil || ephemeral {
		return dir, ephemeral, func() {}, err
	}
	activeProfiles[dir]++
	return dir, false, sync.OnceFunc(func() {
		profilesMu.Lock()
		defer profilesMu.Unlock()
		activeProfiles[dir]--
		if activeProfiles[dir] == 0 {
			delete(activeProfiles, dir)
		}
	}), nil
}

var ErrProfileBusy = errors.New("mini app profile in use")

// Clear removes only a persistent browser profile. A legacy profile
// predates account directories and needs a browser marker of its own.
func (p Profile) Clear(ctx context.Context, legacy bool, allocation func(string, os.FileInfo) (int64, bool)) (int64, error) {
	profilesMu.Lock()
	defer profilesMu.Unlock()
	if p.Root == "" || p.Storage != PerApp && p.Storage != Shared || p.Storage == PerApp && p.App == "" || legacy && p.Storage != PerApp {
		return 0, fs.ErrInvalid
	}
	parts := []string{"shared", profileKey(p.Account)}
	if p.Storage == PerApp {
		parts = []string{"apps", profileKey(p.Account), profileKey(p.App)}
		if legacy {
			parts = []string{"apps", profileKey(p.App)}
		}
	}
	rel := filepath.Join(parts...)
	dir := filepath.Join(p.Root, rel)
	for path := range activeProfiles {
		if strings.EqualFold(path, dir) || strings.HasPrefix(strings.ToLower(path), strings.ToLower(dir)+string(filepath.Separator)) {
			return 0, ErrProfileBusy
		}
	}
	if info, err := os.Lstat(p.Root); err != nil || !info.IsDir() {
		return 0, fs.ErrInvalid
	}
	root, err := os.OpenRoot(p.Root)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	for i := range parts {
		st, err := root.Lstat(filepath.Join(parts[:i+1]...))
		if err != nil || !st.IsDir() {
			return 0, fs.ErrInvalid
		}
	}
	for _, name := range []string{"SingletonLock", "lock", "parent.lock", ".parentlock"} {
		if _, err := root.Lstat(filepath.Join(rel, name)); !errors.Is(err, fs.ErrNotExist) {
			return 0, ErrProfileBusy
		}
	}
	if legacy {
		found := false
		for _, name := range []string{"Local State", "prefs.js", "cookies.sqlite", "Default/Preferences"} {
			if st, err := root.Lstat(filepath.Join(rel, name)); err == nil && st.Mode().IsRegular() {
				found = true
			}
		}
		if !found {
			return 0, fs.ErrInvalid
		}
	}
	var bytes int64
	err = fs.WalkDir(root.FS(), filepath.ToSlash(rel), func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		n, _ := allocation(filepath.Join(p.Root, name), info)
		bytes += n
		return nil
	})
	if err != nil {
		return 0, err
	}
	if err := root.RemoveAll(rel); err != nil {
		return 0, err
	}
	return bytes, nil
}
