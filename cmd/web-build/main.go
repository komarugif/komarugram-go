// SPDX-License-Identifier: Unlicense OR MIT

// Command web-build builds the messenger for a browser: the client as
// WebAssembly (GOOS=js GOARCH=wasm), Go's wasm_exec.js and the page of
// package web, in one directory a web server serves as it is. With -serve
// it also serves that directory, for trying the client on this machine,
// and fetches for the page public files from other origins (relay.go);
// see docs/BUILD_WEB.md.
//
//	go run ./cmd/web-build -serve 127.0.0.1:8080
package main

import (
	"compress/gzip"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"komarugram/pkg/miniapp"
	"komarugram/pkg/program"
	"komarugram/web"
)

// tags are the build tags of the browser's client. SQLite has no locks of
// the system in a browser: sqlite3_dotlk locks a database with a directory
// beside it, which the page's file system in memory keeps as any other.
const tags = "sqlite3_dotlk"

const wasmName = "messenger.wasm"

func main() {
	log.SetFlags(0)
	out := flag.String("o", filepath.Join(os.TempDir(), "komarugram-web"), "output directory")
	serve := flag.String("serve", "", "serve the output at this address once built, for example 127.0.0.1:8080")
	noBuild := flag.Bool("no-build", false, "serve the output as it is, without building it again")
	names := flag.Bool("names", false, "keep the names of the functions in the WebAssembly, for profiles and stacks in the browser's developer tools (some 2% larger)")
	noRelay := flag.Bool("no-relay", false, "disable the relay for badges, external WASM modules, emoji files and fonts")
	flag.Parse()
	if !*noBuild {
		if err := build(*out, *names); err != nil {
			log.Fatal(err)
		}
		log.Printf("built %s", *out)
	}
	if *serve != "" {
		log.Printf("serving %s at http://%s/ (?demo for the demo)", *out, *serve)
		var r *relay
		if !*noRelay {
			var err error
			r, err = newRelay()
			if err != nil {
				log.Fatal(err)
			}
		}
		log.Fatal(http.ListenAndServe(*serve, handler(*out, r)))
	}
}

func build(out string, names bool) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	wasm := filepath.Join(out, wasmName)
	// -s drops the name section too, and the browser's tools then call
	// every function by its number.
	ldflags := "-ldflags=-s -w"
	if names {
		ldflags = "-ldflags=-w"
	}
	cmd := program.Command("go", "build", "-trimpath", "-tags", tags, ldflags, "-o", wasm, "./cmd/messenger")
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go build: %w", err)
	}
	if err := compress(wasm); err != nil {
		return err
	}
	root, err := goEnv("GOROOT")
	if err != nil {
		return err
	}
	if err := copyFile(filepath.Join(out, "wasm_exec.js"), filepath.Join(root, "lib", "wasm", "wasm_exec.js")); err != nil {
		return err
	}
	if err := writeFiles(out, web.Files); err != nil {
		return err
	}
	// The Mini App of -demo, which a page cannot serve itself.
	if err := writeFiles(filepath.Join(out, miniapp.DemoPath), miniapp.DemoFiles()); err != nil {
		return err
	}
	if err := writeIcons(out); err != nil {
		return err
	}
	// The last of the build: it lists the others.
	return writeList(out)
}

func writeFiles(out string, files fs.FS) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	return fs.WalkDir(files, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(out, filepath.FromSlash(path)), b, 0o644)
	})
}

// compress keeps a gzip copy of path beside it, which the server sends to
// browsers that take it: the client is about a fifth of its size so.
func compress(path string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(path + ".gz")
	if err != nil {
		return err
	}
	zw, err := gzip.NewWriterLevel(out, gzip.BestCompression)
	if err != nil {
		out.Close()
		return err
	}
	if _, err := io.Copy(zw, in); err != nil {
		out.Close()
		return err
	}
	if err := zw.Close(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func goEnv(name string) (string, error) {
	b, err := program.Command("go", "env", name).Output()
	if err != nil {
		return "", fmt.Errorf("go env %s: %w", name, err)
	}
	return strings.TrimSpace(string(b)), nil
}

func copyFile(dst, src string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

// contentSecurity is what the page may load and connect to: its own files,
// and Telegram's WebSocket servers. The client compiles WebAssembly, and
// Gio sets the style of the elements it makes. A Mini App is a page of any
// site, in a frame that keeps it from the client (web/miniapp.js); no other
// site may have the client in a frame. Workers, the service worker too, are
// allowed by script-src, and the manifest by default-src.
const contentSecurity = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; " +
	"style-src 'self' 'unsafe-inline'; img-src 'self' blob: data:; media-src 'self' blob:; " +
	"connect-src 'self' wss://*.web.telegram.org; frame-src 'self' https:; frame-ancestors 'self'; object-src 'none'; base-uri 'none'"

// handler serves dir, the client's WebAssembly compressed when the browser
// takes it so, and nothing cached without asking: a build replaces the files,
// and what the page keeps of one (web/offline.js) is its own. With relay
// set it also fetches for the page what other sites refuse it.
func handler(dir string, relay *relay) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Security-Policy", contentSecurity)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if relay != nil && strings.HasPrefix(r.URL.Path, relayPath) {
			relay.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/"+wasmName && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			if serveCompressed(w, r, filepath.Join(dir, wasmName)) {
				return
			}
		}
		files.ServeHTTP(w, r)
	})
}

func serveCompressed(w http.ResponseWriter, r *http.Request, path string) bool {
	plain, err := os.Stat(path)
	if err != nil {
		return false
	}
	f, err := os.Open(path + ".gz")
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.ModTime().Before(plain.ModTime()) {
		return false
	}
	h := w.Header()
	h.Set("Content-Type", "application/wasm")
	h.Set("Content-Encoding", "gzip")
	h.Set("Vary", "Accept-Encoding")
	h.Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	// The loader's progress bar counts the bytes the browser hands it,
	// which are the uncompressed ones.
	h.Set("X-Uncompressed-Length", strconv.FormatInt(plain.Size(), 10))
	if r.Method != http.MethodHead {
		io.Copy(w, f)
	}
	return true
}
