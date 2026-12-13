// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall/js"
)

// choosePageFiles is the file chooser of a browser's page: an <input
// type=file> the page opens. A page cannot read the user's files by path:
// the files chosen are copied into the page's file system in memory, under
// the temporary directory, and their paths there are the choice. A
// cancelled chooser chooses no path.
//
// The browser opens a chooser only shortly after the user's click or key,
// which the frame that handles it is: called later, it fails at once.
func choosePageFiles(ctx context.Context, filter *fileFilter, several bool) fileChoice {
	input := js.Global().Get("document").Call("createElement", "input")
	input.Set("type", "file")
	input.Set("multiple", several)
	if filter != nil {
		input.Set("accept", strings.Join(filter.extensions, ","))
	}
	picked := make(chan js.Value, 1)
	answer := func(v js.Value) {
		select {
		case picked <- v:
		default:
		}
	}
	changed := js.FuncOf(func(this js.Value, args []js.Value) any {
		answer(input.Get("files"))
		return nil
	})
	cancelled := js.FuncOf(func(this js.Value, args []js.Value) any {
		answer(js.Null())
		return nil
	})
	defer changed.Release()
	defer cancelled.Release()
	input.Call("addEventListener", "change", changed)
	input.Call("addEventListener", "cancel", cancelled)
	if err := openPicker(input); err != nil {
		return fileChoice{err: err}
	}
	var files js.Value
	select {
	case files = <-picked:
	case <-ctx.Done():
		return fileChoice{err: ctx.Err()}
	}
	if files.IsNull() || files.IsUndefined() || files.Length() == 0 {
		return fileChoice{}
	}
	if err := os.MkdirAll(os.TempDir(), 0o700); err != nil {
		return fileChoice{err: err}
	}
	dir, err := os.MkdirTemp("", "chosen-")
	if err != nil {
		return fileChoice{err: err}
	}
	var choice fileChoice
	for i := range files.Length() {
		file := files.Index(i)
		data, err := await(ctx, file.Call("arrayBuffer"))
		if err != nil {
			return fileChoice{err: fmt.Errorf("read %s: %w", file.Get("name").String(), err)}
		}
		b := make([]byte, data.Get("byteLength").Int())
		js.CopyBytesToGo(b, js.Global().Get("Uint8Array").New(data))
		// The name is the file's own, never a path: a name of slashes or
		// dots would leave the directory.
		name := strings.NewReplacer("/", "_", "\\", "_").Replace(file.Get("name").String())
		if name == "" || name == "." || name == ".." {
			name = fmt.Sprintf("file-%d", i)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, b, 0o600); err != nil {
			return fileChoice{err: err}
		}
		choice.paths = append(choice.paths, path)
	}
	choice.path = choice.paths[0]
	return choice
}

// openPicker opens input's chooser: showPicker where the browser has it,
// which says when it may not open, and a click elsewhere.
func openPicker(input js.Value) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("file chooser: %v", r)
		}
	}()
	if input.Get("showPicker").Type() == js.TypeFunction {
		input.Call("showPicker")
	} else {
		input.Call("click")
	}
	return nil
}

// await waits for promise, which must not be from inside a JavaScript
// callback, where nothing would settle it.
func await(ctx context.Context, promise js.Value) (js.Value, error) {
	type result struct {
		v   js.Value
		err error
	}
	settled := make(chan result, 1)
	ok := js.FuncOf(func(this js.Value, args []js.Value) any {
		settled <- result{v: args[0]}
		return nil
	})
	fail := js.FuncOf(func(this js.Value, args []js.Value) any {
		settled <- result{err: errors.New(args[0].Call("toString").String())}
		return nil
	})
	promise.Call("then", ok, fail)
	select {
	case r := <-settled:
		ok.Release()
		fail.Release()
		return r.v, r.err
	case <-ctx.Done():
		// The promise settles later, into the buffered channel; its
		// functions stay, as it may still call them.
		return js.Undefined(), ctx.Err()
	}
}
