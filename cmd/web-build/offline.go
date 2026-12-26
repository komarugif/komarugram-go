// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"komarugram/internal/appicon"
	"komarugram/pkg/miniapp"
	"komarugram/pkg/resample"
)

const (
	// listName is the list of the build's files, which the page keeps to
	// open without a network (web/offline.js).
	listName = "files.js"
	// workerName is the page's service worker.
	workerName = "stream.js"
)

// notKept are the files of the output the page does not keep: the client as
// it is, kept compressed; the worker, which the browser keeps by itself; the
// list, which the worker adds; and the page that runs tests.
var notKept = []string{wasmName, workerName, listName, "test.html", "test.js"}

// listed is a file's digest and size, a pair in the list.
type listed struct {
	digest string
	size   int64
}

func (l listed) MarshalJSON() ([]byte, error) { return json.Marshal([]any{l.digest, l.size}) }

// writeIcons writes the icons the manifest and the page name: the round logo,
// and the square one where the system cuts the icon to a shape of its own.
func writeIcons(out string) error {
	round := appicon.Images(192, 512)
	b, err := os.ReadFile(filepath.Join("assets", "logo.png"))
	if err != nil {
		return err
	}
	square, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("assets/logo.png: %w", err)
	}
	for name, im := range map[string]image.Image{
		"icon-192.png":      round[0],
		"icon-512.png":      round[1],
		"icon-maskable.png": resample.Resize(square, 512, 512),
		"icon-apple.png":    resample.Resize(square, 180, 180),
	} {
		var b bytes.Buffer
		if err := png.Encode(&b, im); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, name), b.Bytes(), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// writeList lists what the build wrote to out, for the page to keep, and ends
// the service worker with the build's id: a browser takes a worker for a new
// one by its bytes. It comes last, so that the list never names files that
// are not there yet.
func writeList(out string) error {
	files, err := listFiles(out)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	all := sha256.New()
	for _, name := range names {
		fmt.Fprintf(all, "%s %s\n", files[name].digest, name)
	}
	id := hex.EncodeToString(all.Sum(nil)[:8])
	list, err := json.Marshal(map[string]any{"id": id, "files": files})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, listName), fmt.Appendf(nil, "globalThis.komarugramBuild = %s;\n", list), 0o644); err != nil {
		return err
	}
	worker, err := os.OpenFile(filepath.Join(out, workerName), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(worker, "// build %s\n", id)
	return errors.Join(err, worker.Close())
}

// listFiles reads the files of out the page keeps. Left out are the demo's
// Mini App, which a service worker cannot give to its sandboxed frame, and
// binaries of tests, which are built into the same directory.
func listFiles(out string) (map[string]listed, error) {
	files := map[string]listed{}
	err := filepath.WalkDir(out, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(out, path)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		if d.IsDir() {
			if name == strings.Trim(miniapp.DemoPath, "/") || name != "." && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") || strings.HasSuffix(name, ".test.wasm") || slices.Contains(notKept, name) {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		files[name], err = digest(f)
		return err
	})
	return files, err
}

// digest is the SHA-256 of the SHA-256s of the file's MiBs, which
// web/offline.js can count while the file comes.
func digest(r io.Reader) (listed, error) {
	all, part := sha256.New(), make([]byte, 1<<20)
	var size int64
	for {
		n, err := io.ReadFull(r, part)
		if n > 0 {
			sum := sha256.Sum256(part[:n])
			all.Write(sum[:])
			size += int64(n)
		}
		switch err {
		case nil:
		case io.EOF, io.ErrUnexpectedEOF:
			return listed{hex.EncodeToString(all.Sum(nil)), size}, nil
		default:
			return listed{}, err
		}
	}
}
