// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// TempRoot is a root for the profiles of a test, removed after it with what
// a snap browser kept of them among its own files, which no temporary
// directory holds: some 100 MB a run.
func TempRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	removeSnapRoots(t, root)
	return root
}

// removeSnapRoots removes, after the test, what the snap browsers keep of
// the profiles of root, a directory of the test's own.
func removeSnapRoots(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() {
		for _, dir := range Roots(root)[1:] {
			if err := os.RemoveAll(dir); err != nil {
				t.Errorf("a profile of the test stays: %v", err)
			}
		}
	})
}

// useBrowser has the test open chosen, and the tests after it search for a
// browser again: the search's answer is kept for the choice it ran for.
func useBrowser(t *testing.T, chosen browser) {
	t.Helper()
	forget := func() {
		browserOnce = sync.Once{}
		browserFound = browser{}
		browserSearched.Store(false)
	}
	t.Cleanup(forget)
	t.Setenv(BrowserEnv, chosen.ref)
	forget()
}

// EachBrowser runs the test on the browser the client would open, then on
// one of each other engine the system has: they keep and lock a profile in
// ways of their own.
func EachBrowser(t *testing.T, run func(t *testing.T)) {
	t.Helper()
	picked := findBrowser()
	seen := map[engine]bool{picked.engine: true}
	t.Run("default", run)
	for _, found := range candidates() {
		if !found.found || found.engine != engineChromium && found.engine != engineFirefox || seen[found.engine] || found.usable() != nil {
			continue
		}
		seen[found.engine] = true
		t.Run(filepath.Base(found.ref), func(t *testing.T) {
			useBrowser(t, found)
			run(t)
		})
	}
}
