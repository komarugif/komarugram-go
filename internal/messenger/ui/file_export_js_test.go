// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"os"
	"path/filepath"
	"syscall/js"
	"testing"
)

func TestBrowserExport(t *testing.T) {
	fs := js.Global().Get("fs")
	previous := fs.Get("download")
	var exported []string
	download := js.FuncOf(func(_ js.Value, args []js.Value) any {
		exported = append(exported, args[1].String())
		return nil
	})
	defer download.Release()
	fs.Set("download", download)
	defer fs.Set("download", previous)

	path, err := exportPath("файл.txt")
	if err != nil {
		t.Fatal(err)
	}
	name, err := finishExport(path, os.WriteFile(path, []byte("hello"), 0600))
	if err != nil || name != "файл.txt" || len(exported) != 1 || exported[0] != name {
		t.Fatalf("export %q, %v, %v", name, exported, err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("staging directory remains", err)
	}
	path, err = exportPath("partial.txt")
	if err != nil {
		t.Fatal(err)
	}
	failed := errors.New("incomplete")
	if _, err := finishExport(path, failed); err != failed || len(exported) != 1 {
		t.Fatalf("failed export %v, %v", exported, err)
	}
}
