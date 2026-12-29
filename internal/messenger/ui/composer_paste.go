// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"io"
	"log"
	"net/http"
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
// text, as Telegram Desktop. Text the client copied is pasted with its
// formatting, which goes in entities, the field's, once changed has taken the
// text.
func (c *messageComposer) updatePaste(gtx layout.Context, editor *widget.Editor, target event.Tag, entities *[]model.Entity, changed func()) (saveErr error) {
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
			text := pastedText(string(content))
			a, b := editor.Selection()
			at := runeToU16(editor.Text(), min(a, b))
			if editor.Insert(text) > 0 {
				changed()
				added := copiedEntities(text)
				if model.IsSecretDialog(c.chat) {
					added = withoutCustomEmoji(added)
				}
				*entities = addEntities(*entities, added, at)
			}
		}
	}
	return saveErr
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
	if c.textOnly() {
		return false, nil
	}
	switch typ {
	case clipboard.TypeURIList:
		if paths := localPaths(string(content)); len(paths) > 0 {
			c.ownCopies(paths)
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

// ownCopies makes copies of files chosen, pasted and dropped (chosenCopies) the
// composer's, to remove like the pictures pasted.
func (c *messageComposer) ownCopies(paths []string) {
	if chosenCopies {
		for _, path := range paths {
			c.pasted[path] = nil
		}
	}
}

// removeCopies removes copies that nothing took.
func removeCopies(paths []string) {
	if chosenCopies {
		for _, path := range paths {
			removePasted(path, nil)
		}
	}
}

// savePasted writes a pasted picture to image.png, or another extension where
// the system gave another format, in a directory of its own.
func (c *messageComposer) savePasted(picture []byte) (string, error) {
	dir, err := os.MkdirTemp("", "komarugram-paste-")
	if err != nil {
		return "", err
	}
	name := "image.png"
	switch http.DetectContentType(picture) {
	case "image/jpeg":
		name = "image.jpg"
	case "image/webp":
		name = "image.webp"
	case "image/gif":
		name = "image.gif"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, picture, 0o600); err != nil {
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
