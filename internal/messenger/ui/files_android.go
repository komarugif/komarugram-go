// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"

	"komarugram/internal/crash"
	"komarugram/pkg/intent"
)

// chooseCopies asks for files in Android's dialog, which gives them open and
// tells no path, and copies them.
func chooseCopies(ctx context.Context, filter *fileFilter, several bool) (choice fileChoice) {
	var extensions []string
	if filter != nil {
		extensions = filter.extensions
	}
	files, err := intent.Choose(ctx, extensions, several)
	if err != nil {
		return fileChoice{err: err}
	}
	defer func() {
		for _, f := range files {
			f.Close()
		}
		if choice.err != nil {
			removeCopies(choice.paths)
			choice = fileChoice{err: choice.err}
		}
	}()
	for _, f := range files {
		path, err := copyPath(f.Called)
		if err != nil {
			choice.err = err
			return choice
		}
		choice.paths = append(choice.paths, path)
		if choice.err = copyFile(ctx, path, f); choice.err != nil {
			return choice
		}
	}
	if len(choice.paths) > 0 {
		choice.path = choice.paths[0]
	}
	return choice
}

func copyFile(ctx context.Context, path string, from io.Reader) error {
	to, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(to, untilDone{ctx, from})
	if closed := to.Close(); err == nil {
		err = closed
	}
	return err
}

// untilDone reads r until ctx is done.
type untilDone struct {
	ctx context.Context
	r   io.Reader
}

func (u untilDone) Read(b []byte) (int, error) {
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}
	return u.r.Read(b)
}

// exports are the files chosen to be saved, by the path each is staged at.
var exports sync.Map

// chooseExport asks where to save a file called name before it is there, as
// elsewhere, and returns where to write it.
func chooseExport(ctx context.Context, name string) (string, error) {
	path, err := exportPath(name)
	if err != nil {
		return "", err
	}
	f, err := intent.Create(ctx, filepath.Base(path))
	if err != nil || f == nil {
		_ = os.Remove(filepath.Dir(path))
		return "", err
	}
	exports.Store(path, f)
	return path, nil
}

// handOffExport writes the file at path, written itself with err, where it was
// chosen to be saved, or removes what is there already.
func handOffExport(path string, err error) (string, error) {
	name := filepath.Base(path)
	v, ok := exports.LoadAndDelete(path)
	if !ok {
		return name, err
	}
	to := v.(*intent.File)
	if err == nil {
		var from *os.File
		if from, err = os.Open(path); err == nil {
			_, err = io.Copy(to, from)
			from.Close()
		}
	}
	return to.Called, to.Finish(err)
}

// copySystemPicture puts a PNG picture on the clipboard, which Gio fills with
// text alone here.
func copySystemPicture(png []byte) bool {
	go func() {
		defer crash.Recover("copy picture", nil)
		if err := intent.CopyPicture(png); err != nil {
			log.Printf("copy picture: %v", err)
		}
	}()
	return true
}
