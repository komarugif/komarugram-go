// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// positionalInsert is an insert that names no columns: it gives values to all
// the table has, in their order.
var positionalInsert = regexp.MustCompile(`(?i)\bINSERT(\s+OR\s+\w+)?\s+INTO\s+\w+\s+(VALUES|SELECT)\b`)

// Every insert of the client names its columns. A table only grows, by columns
// with defaults: a build of before then reads and writes a database of after,
// as one run after another was, older or newer. One that named none failed
// once its table had a column more: "table media has 5 columns but 3 values
// were supplied", and the chats loaded no media.
func TestInsertsNameTheirColumns(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	for _, dir := range []string{"internal", "pkg", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for i, line := range strings.Split(string(b), "\n") {
				if positionalInsert.MatchString(line) {
					t.Errorf("%s:%d: an insert names no columns: %s", path, i+1, strings.TrimSpace(line))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
