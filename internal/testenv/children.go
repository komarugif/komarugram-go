// SPDX-License-Identifier: Unlicense OR MIT

package testenv

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// ChildPIDs lists direct children with one of the given executable names on Linux.
// A snapshot reads the process table, so keep it out of frame polling loops.
func ChildPIDs(t testing.TB, names ...string) []string {
	t.Helper()
	paths, err := filepath.Glob("/proc/[0-9]*/stat")
	if err != nil || len(paths) == 0 {
		t.Fatalf("cannot enumerate /proc process stats: %v", err)
	}
	self := strconv.Itoa(os.Getpid())
	var pids []string
	for _, path := range paths {
		stat, err := os.ReadFile(path)
		if err != nil {
			continue // A process may have exited.
		}
		line := string(stat)
		open, end := strings.IndexByte(line, '('), strings.LastIndexByte(line, ')')
		if open < 0 || end <= open || !slices.Contains(names, line[open+1:end]) {
			continue
		}
		fields := strings.Fields(line[end+1:])
		if len(fields) > 1 && fields[1] == self {
			pids = append(pids, filepath.Base(filepath.Dir(path)))
		}
	}
	return pids
}
