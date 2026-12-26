// SPDX-License-Identifier: Unlicense OR MIT

package fonts

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// Copies of the fonts the user chose, for where the file cannot stay where
// it is: a page of a browser is given its bytes, not its place. A copy is
// DIR/<hash>/<the file's own name>, which the settings show.

var (
	keepMu sync.Mutex
	// keeping are the copies made whose choice is not saved yet: Prune
	// leaves them.
	keeping = map[string]bool{}
)

// Keep copies the font file at path into dir and returns the copy, there
// whole or not at all. Prune or Forget settles what becomes of it.
func Keep(dir, path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Size() > MaxSize {
		return "", ErrTooLarge
	}
	in, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer in.Close()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(tmp, sum), in)
	if err == nil {
		err = tmp.Sync()
	}
	if closed := tmp.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return "", err
	}
	kept := filepath.Join(dir, hex.EncodeToString(sum.Sum(nil)[:8]), filepath.Base(path))
	keepMu.Lock()
	defer keepMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(kept), 0o700); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), kept); err != nil {
		return "", err
	}
	keeping[kept] = true
	return kept, nil
}

// Forget removes a copy that Keep made and was turned down, unless files
// has it.
func Forget(dir, kept string, files Files) {
	keepMu.Lock()
	delete(keeping, kept)
	keepMu.Unlock()
	Prune(dir, files)
}

// Prune removes the copies in dir that files, saved now, does not have.
func Prune(dir string, files Files) {
	keepMu.Lock()
	defer keepMu.Unlock()
	used := map[string]bool{}
	for _, r := range Roles {
		used[Of(files, r)] = true
		delete(keeping, Of(files, r))
	}
	folders, _ := os.ReadDir(dir)
	for _, folder := range folders {
		if !folder.IsDir() {
			// A copy cut off, or being made: Keep renames it within dir.
			continue
		}
		inside := filepath.Join(dir, folder.Name())
		copies, _ := os.ReadDir(inside)
		for _, c := range copies {
			if path := filepath.Join(inside, c.Name()); !used[path] && !keeping[path] {
				os.Remove(path)
			}
		}
		// Not empty, it stays.
		os.Remove(inside)
	}
}
