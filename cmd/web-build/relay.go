// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"komarugram/internal/messenger/emojipacks"
	"komarugram/internal/messenger/peerbadges"
	"komarugram/internal/messenger/scriptfonts"
	"komarugram/internal/messenger/wasmmodule"
)

const relayPath = "/relay/"

// Each entry is one public HTTPS file and its download limit. The browser
// never supplies a scheme, an arbitrary file under a directory or a query.
type relay struct {
	files  map[string]int64
	client *http.Client
}

func newRelay() (*relay, error) {
	files := make(map[string]int64)
	for _, address := range peerbadges.Sources() {
		files[address] = 8 << 20
	}
	for _, m := range []wasmmodule.Module{wasmmodule.AVCDec, wasmmodule.AACDec, wasmmodule.LangID, wasmmodule.GramWallet} {
		files[m.URL] = wasmmodule.MaxModule
	}
	packs, err := emojipacks.ReadIndex(context.Background(), emojipacks.Official())
	if err != nil {
		return nil, err
	}
	for _, pack := range packs {
		for _, file := range pack.Files {
			if strings.HasPrefix(file.URL, "https://") {
				files[file.URL] = file.Size
			}
		}
	}
	for _, f := range scriptfonts.Catalog() {
		files[f.URL] = f.Size
	}
	client := &http.Client{
		Timeout: 2 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || files[req.URL.String()] == 0 {
				return errors.New("redirect outside the relay or too many redirects")
			}
			return nil
		},
	}
	return &relay{files: files, client: client}, nil
}

func (r *relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	target := "https://" + strings.TrimPrefix(req.URL.EscapedPath(), relayPath)
	limit := r.files[target]
	if limit == 0 || req.URL.RawQuery != "" || req.URL.ForceQuery {
		http.Error(w, "not relayed", http.StatusForbidden)
		return
	}
	out, err := http.NewRequestWithContext(req.Context(), req.Method, target, nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	for _, name := range []string{"Accept", "If-None-Match", "If-Modified-Since"} {
		if v := req.Header.Get(name); v != "" {
			out.Header.Set(name, v)
		}
	}
	resp, err := r.client.Do(out)
	if err != nil {
		log.Printf("relay %s: %v", target, err)
		http.Error(w, "upstream failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.ContentLength > limit {
		http.Error(w, "invalid upstream response", http.StatusBadGateway)
		return
	}
	h := w.Header()
	for _, name := range []string{"Content-Type", "ETag", "Last-Modified"} {
		if v := resp.Header.Get(name); v != "" {
			h.Set(name, v)
		}
	}
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	if req.Method == http.MethodGet {
		io.Copy(w, io.LimitReader(resp.Body, limit))
	}
}
