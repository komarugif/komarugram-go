// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// The relay passes on what the page may ask for, and nothing else reaches
// the site: not another file of it, not a step out of an allowed folder,
// not another method, not a redirect elsewhere.
func TestRelayAllowsOnlyItsAddresses(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.RequestURI())
		mu.Unlock()
		switch r.URL.Path {
		case "/list", "/gist/raw/badges.txt":
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Set-Cookie", "kept=no")
			io.WriteString(w, "list of "+r.URL.RequestURI())
		case "/gist/raw/away":
			http.Redirect(w, r, "/secret", http.StatusFound)
		default:
			http.Error(w, "should not be asked", http.StatusTeapot)
		}
	}))
	defer site.Close()
	host := strings.TrimPrefix(site.URL, "https://")
	r := newRelay([]string{site.URL + "/list", site.URL + "/gist/raw/"})
	r.client.Transport = site.Client().Transport
	page := httptest.NewServer(handler(t.TempDir(), r))
	defer page.Close()

	get := func(method, rest string) (int, string, http.Header) {
		t.Helper()
		req, err := http.NewRequest(method, page.URL+relayPath+rest, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), resp.Header
	}

	status, body, _ := get("GET", "")
	var listed struct{ Prefixes []string }
	if err := json.Unmarshal([]byte(body), &listed); status != 200 || err != nil || len(listed.Prefixes) != 2 {
		t.Fatalf("the list: %d %q %v", status, body, err)
	}
	for rest, want := range map[string]string{
		"https/" + host + "/list":                "list of /list",
		"https/" + host + "/list?since=1":        "list of /list?since=1",
		"https/" + host + "/gist/raw/badges.txt": "list of /gist/raw/badges.txt",
	} {
		status, body, h := get("GET", rest)
		if status != 200 || body != want || h.Get("Set-Cookie") != "" || h.Get("Content-Type") != "text/plain" {
			t.Errorf("%s: %d %q, cookie %q", rest, status, body, h.Get("Set-Cookie"))
		}
	}
	mu.Lock()
	before := len(asked)
	mu.Unlock()
	for _, rest := range []string{
		"https/" + host + "/secret",
		"https/" + host + "/listing",
		"https/" + host + "/gist/raw/../../secret",
		"https/" + host + "/gist/raw/%2e%2e/%2e%2e/secret",
		"https/" + host + "/gist/raw/a%2fb",
		"https/example.com/list",
		"http/" + host + "/list",
	} {
		if status, _, _ := get("GET", rest); status != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", rest, status)
		}
	}
	if status, _, _ := get("POST", "https/"+host+"/list"); status != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d, want 405", status)
	}
	if status, _, _ := get("GET", "https/"+host+"/gist/raw/away"); status != http.StatusBadGateway {
		t.Errorf("redirect out: %d, want 502", status)
	}
	mu.Lock()
	defer mu.Unlock()
	if got := asked[before:]; len(got) != 1 || got[0] != "/gist/raw/away" {
		t.Errorf("the site was asked %q, want only the redirecting file", got)
	}
}

// Without a relay the page's server answers nothing at its path, and the
// loader goes on without one.
func TestNoRelay(t *testing.T) {
	page := httptest.NewServer(handler(t.TempDir(), nil))
	defer page.Close()
	resp, err := http.Get(page.URL + relayPath)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("relay path without a relay: %d", resp.StatusCode)
	}
}
