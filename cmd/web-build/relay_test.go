// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"komarugram/internal/messenger/emojipacks"
	"komarugram/internal/messenger/peerbadges"
	"komarugram/internal/messenger/scriptfonts"
	"komarugram/internal/messenger/wasmmodule"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestRelayAllowsOnlyItsAddresses(t *testing.T) {
	r, err := newRelay()
	if err != nil {
		t.Fatal(err)
	}
	page := handler(t.TempDir(), r)
	get := func(method, file string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, relayPath+file, nil)
		req.Header.Set("Cookie", "private=yes")
		w := httptest.NewRecorder()
		page.ServeHTTP(w, req)
		return w
	}
	packs, err := emojipacks.ReadIndex(t.Context(), emojipacks.Official())
	if err != nil {
		t.Fatal(err)
	}
	urls := append(peerbadges.Sources(), wasmmodule.AVCDec.URL, wasmmodule.AACDec.URL, wasmmodule.LangID.URL, wasmmodule.GramWallet.URL)
	for _, p := range packs {
		for _, f := range p.Files {
			if f.URL != "" {
				urls = append(urls, f.URL)
			}
		}
	}
	for _, f := range scriptfonts.Catalog() {
		urls = append(urls, f.URL)
	}
	for _, address := range urls {
		r.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() != address || req.Header.Get("Cookie") != "" {
				t.Fatalf("unexpected request %v", req)
			}
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Set-Cookie": {"kept=no"}, "Content-Type": {"text/plain"}},
				Body:       io.NopCloser(strings.NewReader("file")),
			}, nil
		})
		w := get("GET", strings.TrimPrefix(address, "https://"))
		if w.Code != 200 || w.Body.String() != "file" || w.Header().Get("Set-Cookie") != "" || w.Header().Get("Content-Type") != "text/plain" {
			t.Errorf("%s: %v", address, w)
		}
	}
	r.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected upstream request %v", req.URL)
		return nil, nil
	})
	file := strings.TrimPrefix(wasmmodule.LangID.URL, "https://")
	for _, rest := range []string{
		"",
		"https/" + file,
		"example.com/list",
		file + "?q=1",
		file + "x",
		file + "/../secret",
		file + "/%2e%2e/secret",
		file + "%2fother",
		strings.TrimSuffix(file, "langid.wasm.zst") + "other",
	} {
		if w := get("GET", rest); w.Code != 403 {
			t.Errorf("%s: %d, want 403", rest, w.Code)
		}
	}
	if w := get("POST", file); w.Code != 405 {
		t.Errorf("POST: %d, want 405", w.Code)
	}
	r.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != wasmmodule.LangID.URL {
			t.Fatalf("followed redirect to %v", req.URL)
		}
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"/secret"}}, Body: http.NoBody}, nil
	})
	if w := get("GET", file); w.Code != 502 {
		t.Errorf("redirect: %d, want 502", w.Code)
	}
}

func TestNoRelay(t *testing.T) {
	w := httptest.NewRecorder()
	handler(t.TempDir(), nil).ServeHTTP(w, httptest.NewRequest("GET", relayPath+"example.com/list", nil))
	if w.Code != 404 {
		t.Fatalf("relay path without a relay: %d", w.Code)
	}
}
