// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"komarugram/web"
)

// The page keeps every file of a build and no other, and a changed file is a
// new build, which the browser sees by the service worker's bytes.
func TestListOfABuild(t *testing.T) {
	out := t.TempDir()
	list := func() (files, worker string) {
		t.Helper()
		if err := writeFiles(out, web.Files); err != nil {
			t.Fatal(err)
		}
		if err := writeList(out); err != nil {
			t.Fatal(err)
		}
		f, err := os.ReadFile(filepath.Join(out, listName))
		if err != nil {
			t.Fatal(err)
		}
		w, err := os.ReadFile(filepath.Join(out, workerName))
		if err != nil {
			t.Fatal(err)
		}
		return string(f), string(w)
	}
	for _, name := range []string{wasmName, wasmName + ".gz", "account.test.wasm", ".hidden"} {
		if err := os.WriteFile(filepath.Join(out, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, worker := list()
	for _, name := range []string{"index.html", "loader.js", "store-worker.js", "windows.css", "manifest.json", wasmName + ".gz"} {
		if !strings.Contains(files, `"`+name+`":[`) {
			t.Errorf("%s is not listed", name)
		}
	}
	for _, name := range append([]string{"account.test.wasm", ".hidden"}, notKept...) {
		if strings.Contains(files, `"`+name+`"`) {
			t.Errorf("%s is listed", name)
		}
	}
	if again, w := list(); again != files || w != worker {
		t.Error("the same files are another build")
	}
	if err := os.WriteFile(filepath.Join(out, wasmName+".gz"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, w := list(); changed == files || w == worker {
		t.Error("a changed file is the same build")
	}
}

// Every file the page and its scripts load is one that the page keeps.
func TestPageLoadsListedFiles(t *testing.T) {
	page, err := web.Files.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	made := []string{listName, "wasm_exec.js", "icon-192.png", "icon-apple.png"}
	for _, m := range regexp.MustCompile(`(?:src|href)="([^"]+)"`).FindAllSubmatch(page, -1) {
		name := string(m[1])
		if _, err := web.Files.ReadFile(name); err != nil && !strings.Contains(strings.Join(made, " "), name) {
			t.Errorf("index.html loads %s, which is not in package web", name)
		}
	}
}

// web/offline.test.js counts the same digest of the same bytes.
func TestDigest(t *testing.T) {
	got, err := digest(bytes.NewReader(bytes.Repeat([]byte("komaru"), 400000)))
	if err != nil {
		t.Fatal(err)
	}
	if want := "2da4db427a8be27253c97b7632a775b295d2c9122891a800feee11e2283c39b3"; got.size != 2400000 || got.digest != want {
		t.Errorf("%s of %d bytes, want %s", got.digest, got.size, want)
	}
}
