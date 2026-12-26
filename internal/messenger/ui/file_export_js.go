// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"syscall/js"
)

// openLocalFile passes a path only to our in-memory file system, never to a URL handler.
func openLocalFile(path, name string) (err error) {
	defer func() {
		if v := recover(); v != nil {
			if e, ok := v.(js.Error); ok {
				err = e
				return
			}
			panic(v)
		}
	}()
	js.Global().Get("fs").Call("download", path, name)
	return nil
}

// Keep the page and its relative media links together in one download.
func exportHTML(path string) (string, error) {
	dir := filepath.Dir(path)
	defer os.RemoveAll(dir)
	dst, err := exportPath(filepath.Base(dir) + ".zip")
	if err != nil {
		return "", err
	}
	return finishExport(dst, zipPage(dst, dir))
}

func zipPage(dst, dir string) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	w := zip.NewWriter(f)
	err = w.AddFS(os.DirFS(dir))
	if closeErr := w.Close(); err == nil {
		err = closeErr
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// chooseExport is where a file called name is written: the browser asks where
// to save it, or does not, once it is whole.
func chooseExport(_ context.Context, name string) (string, error) { return exportPath(name) }

// handOffExport gives the browser the file at path, written with err.
func handOffExport(path string, err error) (string, error) {
	name := filepath.Base(path)
	if err == nil {
		err = openLocalFile(path, name)
	}
	return name, err
}
