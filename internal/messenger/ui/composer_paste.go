// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// updatePaste takes Ctrl+V before the field: files, then a picture, then
// text, as Telegram Desktop.
func (c *messageComposer) updatePaste(gtx layout.Context, editor *widget.Editor, target event.Tag) (changed bool, saveErr error) {
	for {
		_, e, ok := c.shortcuts.next(gtx, editor, "composer.paste")
		if !ok {
			break
		}
		if e.State == key.Press {
			if handled, err := c.readClipboard(gtx, target); handled {
				saveErr = err
			}
		}
	}
	for {
		ev, ok := gtx.Event(
			transfer.TargetFilter{Target: target, Type: clipboard.TypeURIList},
			transfer.TargetFilter{Target: target, Type: clipboard.TypePNG},
			transfer.TargetFilter{Target: target, Type: clipboard.TypeText},
		)
		if !ok {
			break
		}
		e, ok := ev.(transfer.DataEvent)
		if !ok {
			continue
		}
		r := e.Open()
		content, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			continue
		}
		if handled, err := c.pasteAttachment(e.Type, content); handled {
			saveErr = err
			continue
		}
		switch e.Type {
		case clipboard.TypeURIList:
			gtx.Execute(clipboard.ReadCmd{Tag: target, Types: []string{clipboard.TypePNG, clipboard.TypeText}})
		case clipboard.TypeText:
			if editor.Insert(string(content)) > 0 {
				changed = true
			}
		}
	}
	return changed, saveErr
}

// readClipboard asks for what is to be pasted, which comes to target, or
// takes the files the system gives at once, and reports whether it did.
func (c *messageComposer) readClipboard(gtx layout.Context, target event.Tag) (bool, error) {
	types := []string{clipboard.TypeText}
	if c.permissions(c.chat).Any(model.SendAttachments) {
		if c.clipboardAttachment != nil {
			typ, content := c.clipboardAttachment()
			if handled, err := c.pasteAttachment(typ, content); handled {
				return true, err
			}
		}
		types = []string{clipboard.TypeURIList, clipboard.TypePNG, clipboard.TypeText}
	}
	gtx.Execute(clipboard.ReadCmd{Tag: target, Types: types})
	return false, nil
}

func (c *messageComposer) pasteAttachment(typ string, content []byte) (bool, error) {
	switch typ {
	case clipboard.TypeURIList:
		if paths := localPaths(string(content)); len(paths) > 0 {
			c.ownPageCopies(paths)
			c.files.addPaths(c, paths, false)
			return true, nil
		}
	case clipboard.TypePNG:
		path, err := c.savePasted(content)
		if err == nil {
			c.files.addPaths(c, []string{path}, false)
		}
		return true, err
	}
	return false, nil
}

// localPaths are the files of a text/uri-list, nil unless all are local.
func localPaths(list string) []string {
	var paths []string
	for _, line := range strings.Split(list, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || u.Scheme != "file" || u.Path == "" {
			return nil
		}
		path := u.Path
		if runtime.GOOS == "windows" {
			if u.Host != "" && u.Host != "localhost" {
				path = `\\` + u.Host + path
			} else {
				path = strings.TrimPrefix(path, "/")
			}
			path = filepath.FromSlash(path)
		} else if u.Host != "" && u.Host != "localhost" {
			if name, _ := os.Hostname(); u.Host != name {
				return nil
			}
		}
		paths = append(paths, path)
	}
	return paths
}

// pageCopies says that files pasted and dropped are copies the browser's page
// made of them, each in a temporary directory of its own.
const pageCopies = runtime.GOOS == "js"

// ownPageCopies makes the copies the composer's, to remove like the pictures
// pasted.
func (c *messageComposer) ownPageCopies(paths []string) {
	if pageCopies {
		for _, path := range paths {
			c.pasted[path] = nil
		}
	}
}

// removePageCopies removes copies that nothing took.
func removePageCopies(paths []string) {
	if pageCopies {
		for _, path := range paths {
			removePasted(path, nil)
		}
	}
}

// savePasted writes a pasted picture to image.png in a directory of its own.
func (c *messageComposer) savePasted(png []byte) (string, error) {
	dir, err := os.MkdirTemp("", "komarugram-paste-")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "image.png")
	if err := os.WriteFile(path, png, 0o600); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	c.pasted[path] = nil
	return path, nil
}

// forgetPasted removes pasted pictures among paths, or all not uploading.
func (c *messageComposer) forgetPasted(paths []string) {
	for path, inspected := range c.pasted {
		if paths == nil && !c.uploading[path] || slices.Contains(paths, path) {
			delete(c.pasted, path)
			delete(c.uploading, path)
			removePasted(path, inspected)
		}
	}
}

func removePasted(path string, inspected <-chan struct{}) {
	remove := func() {
		if err := os.RemoveAll(filepath.Dir(path)); err != nil {
			log.Printf("remove temporary attachment: %v", err)
		}
	}
	if inspected != nil {
		// Windows cannot delete the PNG while its preview worker has it open.
		select {
		case <-inspected:
		default:
			go func() {
				defer crash.Recover("remove temporary attachment", nil)
				<-inspected
				remove()
			}()
			return
		}
	}
	remove()
}
