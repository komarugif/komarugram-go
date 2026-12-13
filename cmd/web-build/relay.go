// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// relayPath is where the page asks for what a browser refuses it: GET
// relayPath+"https/HOST/PATH?QUERY" is https://HOST/PATH?QUERY, fetched by
// the server, and GET relayPath alone lists what may be asked for, which
// the page's loader sends there.
const relayPath = "/relay/"

// maxRelayed is how much of an answer is passed on: the badges' lists are
// some tens of KiB.
const maxRelayed = 8 << 20

// relay fetches for the page the files the client reads from other sites,
// which a browser refuses to a page of another origin (CORS, and the
// page's CSP): only those under prefixes, an allowlist, and with GET or
// HEAD. It is not a proxy for anything else: what the page asks for it is
// given or refused, never followed to another site.
type relay struct {
	prefixes []string
	client   *http.Client
}

func newRelay(prefixes []string) *relay {
	r := &relay{prefixes: prefixes}
	r.client = &http.Client{
		Timeout: 30 * time.Second,
		// A redirect is followed only to where the page may ask itself.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if !r.allowed(req.URL) {
				return errors.New("redirect out of the allowed addresses")
			}
			return nil
		},
	}
	return r
}

// allowed reports whether u is https, has a clean path, and is one of the
// prefixes or under one that ends in a slash.
func (r *relay) allowed(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	// No dot segments nor escaped dots, slashes or backslashes, which the
	// site might read as a step out of the prefix.
	p := u.EscapedPath()
	if p == "" || path.Clean(p) != p && path.Clean(p)+"/" != p || strings.ContainsAny(p, "\\") {
		return false
	}
	if lower := strings.ToLower(p); strings.Contains(lower, "%2e") || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
		return false
	}
	address := u.Scheme + "://" + u.Host + u.EscapedPath()
	for _, prefix := range r.prefixes {
		if address == prefix || strings.HasSuffix(prefix, "/") && strings.HasPrefix(address, prefix) {
			return true
		}
	}
	return false
}

func (r *relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rest := strings.TrimPrefix(req.URL.EscapedPath(), relayPath)
	if rest == "" {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			Prefixes []string `json:"prefixes"`
		}{r.prefixes})
		return
	}
	scheme, address, ok := strings.Cut(rest, "/")
	if !ok || scheme != "https" {
		http.Error(w, "not relayed", http.StatusForbidden)
		return
	}
	target, err := url.Parse("https://" + address)
	if err == nil {
		target.RawQuery = req.URL.RawQuery
	}
	if err != nil || !r.allowed(target) {
		http.Error(w, "not relayed", http.StatusForbidden)
		return
	}
	out, err := http.NewRequestWithContext(req.Context(), req.Method, target.String(), nil)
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
		log.Printf("relay %s: %v", target.Redacted(), err)
		http.Error(w, "upstream failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	h := w.Header()
	for _, name := range []string{"Content-Type", "ETag", "Last-Modified"} {
		if v := resp.Header.Get(name); v != "" {
			h.Set(name, v)
		}
	}
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	if req.Method == http.MethodGet {
		io.Copy(w, io.LimitReader(resp.Body, maxRelayed))
	}
}
