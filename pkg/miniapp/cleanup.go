// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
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

// snapRoot is where the browser of the snap name keeps the profiles of
// root. A snap sees a /tmp of its own and no hidden directory of the home,
// the cache and the configuration among them: the profile goes where the
// snap keeps its own files, ~/snap/<name>/common, or the browser would
// open one of its own nobody here can read. Each root gets one of its own
// there.
func snapRoot(home, name, root string) string {
	return filepath.Join(home, "snap", name, "common", "komarugram-go", "miniapp", profileKey(root))
}

// cacheRoot is where Chromium keeps the disk caches of the profiles of
// root, "" for beside them: for a profile in the user's configuration
// directory, at the same path in the cache directory (GetUserCacheDirectory
// of its base::PathService, on Linux and macOS).
func cacheRoot(root string) string {
	config, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(config, root)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return ""
	}
	cache, err := os.UserCacheDir()
	if err != nil || cache == config {
		return ""
	}
	return filepath.Join(cache, rel)
}

// Roots are the directories the profiles of root are in: root itself, there
// or not, the one Chromium keeps their caches in, and those the snap
// browsers that ran on them keep, whichever browser is used now.
func Roots(root string) []string {
	roots := []string{root}
	if dir := cacheRoot(root); dir != "" {
		if info, err := os.Lstat(dir); err == nil && info.IsDir() {
			roots = append(roots, dir)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return roots
	}
	snaps, _ := os.ReadDir(filepath.Join(home, "snap"))
	for _, snap := range snaps {
		dir := snapRoot(home, snap.Name(), root)
		if info, err := os.Lstat(dir); err == nil && info.IsDir() {
			roots = append(roots, dir)
		}
	}
	return roots
}

var ErrProfileBusy = errors.New("mini app profile in use")

// inUse reports whether a browser runs on the profile in dir: one of this
// process, or one an earlier run left behind, which still answers on its
// debugging port. The browsers' own locks do not tell: Firefox leaves
// .parentlock and lock in the profile when it quits, and Chromium its
// SingletonLock when it is killed.
//
// It runs with profilesMu held.
func inUse(dir string) bool {
	for path := range activeProfiles {
		if strings.EqualFold(path, dir) || strings.HasPrefix(strings.ToLower(path), strings.ToLower(dir)+string(filepath.Separator)) {
			return true
		}
	}
	return checkNotRunning(dir) != nil || checkFirefoxNotRunning(dir) != nil
}

// anyInUse is inUse for a directory of profiles.
func anyInUse(dir string) bool {
	entries, _ := os.ReadDir(dir)
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.IsDir() && inUse(filepath.Join(dir, e.Name())) })
}

// IsProfile reports whether dir is a browser's profile, or the caches of
// one, by what is in it, and not a directory of profiles.
func IsProfile(dir string) bool { return browserOf(dir) != "" }

// ClearAccount removes every profile of account from Roots of root, as Clear
// does one: for an account that is gone, whose Mini Apps would stay signed
// in. It returns what they took, 0 without any.
func ClearAccount(ctx context.Context, root, account string, allocation func(string, os.FileInfo) (int64, bool)) (int64, error) {
	if root == "" {
		return 0, fs.ErrInvalid
	}
	profilesMu.Lock()
	defer profilesMu.Unlock()
	type found struct{ root, rel string }
	var dirs []found
	for _, root := range Roots(root) {
		for _, kind := range []string{"apps", "shared"} {
			parts := []string{kind, profileKey(account)}
			there, err := clearable(root, parts, false)
			if err != nil {
				return 0, err
			}
			dir := filepath.Join(parts...)
			if !there || kind == "apps" && IsProfile(filepath.Join(root, dir)) {
				// Of an earlier version, a Mini App's named as the account.
				continue
			}
			if kind == "apps" && anyInUse(filepath.Join(root, dir)) {
				return 0, ErrProfileBusy
			}
			dirs = append(dirs, found{root, dir})
		}
	}
	// Android keeps what is in them by itself.
	defer tidyProfiles(root)
	var bytes int64
	for _, d := range dirs {
		n, err := clearProfile(ctx, d.root, d.rel, allocation)
		bytes += n
		if err != nil {
			return bytes, err
		}
	}
	return bytes, nil
}

// parts is the path of a persistent profile inside its root, nil for none.
func (p Profile) parts(legacy bool) []string {
	switch {
	case p.Root == "":
		return nil
	case p.Storage == Shared && !legacy:
		return []string{"shared", profileKey(p.Account)}
	case p.Storage == Sites && p.App != "" && !legacy:
		return []string{"sites", profileKey(p.App)}
	case p.Storage == PerApp && p.App != "" && legacy:
		return []string{"apps", profileKey(p.App)}
	case p.Storage == PerApp && p.App != "":
		return []string{"apps", profileKey(p.Account), profileKey(p.App)}
	}
	return nil
}

// Place is a directory a profile, or a part of it, is kept in.
type Place struct {
	Dir string
	// Browser is what its files are of, "" when they do not tell.
	Browser string
}

func (p Place) String() string {
	if p.Browser == "" {
		return p.Dir
	}
	return p.Dir + " (" + p.Browser + ")"
}

// marks are the files and directories that tell a browser's profile, and
// whose it is.
var marks = []struct{ name, browser string }{
	{"prefs.js", "Firefox"}, {"cookies.sqlite", "Firefox"},
	{"EBWebView", "WebView2"}, {"Android WebView", "WebView"},
	{"Local State", "Chromium"}, {"Default/Preferences", "Chromium"},
	{"Default/Cache", "Chromium's cache"}, {"Default/Code Cache", "Chromium's cache"},
}

// browserOf is whose the profile in dir is, by what is in it.
func browserOf(dir string) string {
	for _, m := range marks {
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(m.name))); err == nil {
			return m.browser
		}
	}
	return ""
}

// Places are the directories the profile is in now, for telling the user.
func (p Profile) Places(legacy bool) []Place {
	parts := p.parts(legacy)
	if parts == nil {
		return nil
	}
	var places []Place
	for _, root := range Roots(p.Root) {
		dir := filepath.Join(root, filepath.Join(parts...))
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			continue
		}
		place := Place{Dir: dir, Browser: browserOf(dir)}
		if home, err := os.UserHomeDir(); err == nil {
			if rel, err := filepath.Rel(filepath.Join(home, "snap"), dir); err == nil && filepath.IsLocal(rel) {
				name, _, _ := strings.Cut(rel, string(filepath.Separator))
				place.Browser = strings.TrimPrefix(place.Browser+", snap "+name, ", ")
			}
		}
		places = append(places, place)
	}
	return places
}

// Clear removes a persistent browser profile, from every one of Roots it is
// in, and returns what it took. Nothing is removed when a browser runs on
// any of them. A legacy profile predates account directories and needs a
// browser marker of its own.
func (p Profile) Clear(ctx context.Context, legacy bool, allocation func(string, os.FileInfo) (int64, bool)) (int64, error) {
	profilesMu.Lock()
	defer profilesMu.Unlock()
	parts := p.parts(legacy)
	if parts == nil {
		return 0, fs.ErrInvalid
	}
	var roots []string
	for _, root := range Roots(p.Root) {
		found, err := clearable(root, parts, legacy)
		if err != nil {
			return 0, err
		}
		if found {
			roots = append(roots, root)
		}
	}
	if len(roots) == 0 {
		return 0, fmt.Errorf("%s: %w", filepath.Join(p.Root, filepath.Join(parts...)), fs.ErrNotExist)
	}
	defer tidyProfiles(p.Root)
	var bytes int64
	for _, root := range roots {
		n, err := clearProfile(ctx, root, filepath.Join(parts...), allocation)
		bytes += n
		if err != nil {
			return bytes, err
		}
	}
	return bytes, nil
}

// clearable reports whether the profile at parts of dir is there, and why
// it may not go. No directory on the way to it may be a link.
func clearable(dir string, parts []string, legacy bool) (bool, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fs.ErrInvalid
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, err
	}
	defer root.Close()
	for i := range parts {
		st, err := root.Lstat(filepath.Join(parts[:i+1]...))
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !st.IsDir() {
			return false, fs.ErrInvalid
		}
	}
	rel := filepath.Join(parts...)
	if inUse(filepath.Join(dir, rel)) {
		return false, ErrProfileBusy
	}
	if !legacy {
		return true, nil
	}
	if browserOf(filepath.Join(dir, rel)) == "" {
		return false, fmt.Errorf("%s: no browser's profile: %w", filepath.Join(dir, rel), fs.ErrInvalid)
	}
	return true, nil
}

// removeTries is how many times what a browser that is quitting still
// writes is removed, removePause apart.
const (
	removeTries = 5
	removePause = 200 * time.Millisecond
)

// clearProfile removes the directory rel of dir and returns what it took,
// of a part too when an error leaves the rest: it names what stays.
func clearProfile(ctx context.Context, dir, rel string, allocation func(string, os.FileInfo) (int64, bool)) (int64, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	// measure adds up the files there are, and names one, or a directory
	// with none.
	measure := func(ctx context.Context) (bytes int64, one string, err error) {
		file := false
		err = fs.WalkDir(root.FS(), filepath.ToSlash(rel), func(name string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if d.IsDir() {
				if !file {
					one = name
				}
				// What a browser copies from its own installation may keep
				// the modes it has there, read-only in some systems'
				// packages: nothing goes from such a directory, although
				// it is the user's.
				if info, err := d.Info(); err == nil && info.Mode().Perm()&0o700 != 0o700 {
					return root.Chmod(name, info.Mode().Perm()|0o700)
				}
				return nil
			}
			if !file {
				one, file = name, true
			}
			if !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			n, _ := allocation(filepath.Join(dir, name), info)
			bytes += n
			return nil
		})
		return bytes, one, err
	}
	bytes, _, err := measure(ctx)
	if err != nil {
		return 0, err
	}
	for range removeTries {
		if err = root.RemoveAll(rel); err == nil {
			return bytes, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(removePause):
		}
	}
	// The error of RemoveAll names the profile alone.
	left, one, _ := measure(context.WithoutCancel(ctx))
	var path *fs.PathError
	if errors.As(err, &path) {
		err = path.Err
	}
	return max(0, bytes-left), fmt.Errorf("%s: %w", filepath.Join(dir, filepath.FromSlash(one)), err)
}
