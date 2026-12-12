// SPDX-License-Identifier: Unlicense OR MIT

package lyrics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLinesFollowSourceTime(t *testing.T) {
	s := Parse("\uFEFF[ar:Test]\r\n[offset:250]\n[00:02.30][00:04.300]second\n[00:01.0]first\n[00:99.23]bad\n")
	if !s.Timed || len(s.Lines) != 3 || s.Active(0) != -1 || s.Active(750*time.Millisecond) != 0 || s.Active(2050*time.Millisecond) != 1 || s.Active(4050*time.Millisecond) != 2 || s.Active(time.Second) != 0 {
		t.Fatal(s)
	}
	if plain := Parse("first\nsecond"); plain.Timed || len(plain.Lines) != 2 || plain.Active(time.Hour) != -1 {
		t.Fatal(plain)
	}
}

type memoryCache map[string][]byte

func (m memoryCache) Get(_ context.Context, key string, value any) (bool, error) {
	b, ok := m[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(b, value)
}
func (m memoryCache) Put(_ context.Context, key string, value any) error {
	b, e := json.Marshal(value)
	m[key] = b
	return e
}

func TestRedLookup(t *testing.T) {
	const id = "GBDUW0700005"
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		if s := r.UserAgent(); s != "komarugram-go/0.1 (https://github.com/komarugif/komarugram-go; komarugif@gmail.com)" {
			t.Errorf("identity %q", s)
		}
		switch r.URL.Path {
		case "/search.json":
			if r.URL.Query().Get("q") != "Artist Song" {
				t.Error(r.URL)
			}
			_, _ = w.Write([]byte(`{"hits":[{"isrc":"GBDUW0700005","title":"Song","artist":"Artist","duration":180},{"isrc":"US23A8927944","title":"Song (Live)","artist":"Artist","duration":250}]}`))
		case "/s/" + id + ".json":
			_, _ = w.Write([]byte(`{"files":{"lrc":"https://lrc.red/s/GBDUW0700005.lrc"}}`))
		case "/s/" + id + ".lrc":
			_, _ = w.Write([]byte("[00:00.50]Synthetic line"))
		default:
			t.Error(r.URL)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	c := Client{http: server.Client(), base: server.URL}
	track := Track{Title: "Song", Artist: "Artist", Duration: 180 * time.Second}
	cache := memoryCache{}
	if r := c.Lookup(t.Context(), track, cache, false, nil); r.Err != ErrConsent || count != 0 {
		t.Fatal(r, count)
	}
	r := c.Lookup(t.Context(), track, cache, true, nil)
	if r.Err != nil || r.Recording.ISRC != id || !r.Song.Timed || count != 3 {
		t.Fatal(r, count)
	}
	if r = c.Lookup(t.Context(), track, cache, false, nil); r.Err != nil || r.Song.Active(time.Second) != 0 || count != 3 {
		t.Fatal(r, count)
	}
	track.Duration = 4 * time.Minute
	r = c.Lookup(t.Context(), track, cache, true, nil)
	if len(r.Choices) != 2 || len(r.Song.Lines) != 0 || count != 4 {
		t.Fatal(r, count)
	}
	picked := Recording{ISRC: id}
	if r = c.Lookup(t.Context(), track, cache, true, &picked); r.Err != nil || r.Recording.ISRC != id {
		t.Fatal(r)
	}
}

func TestRedMissAndCooldown(t *testing.T) {
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		if count == 1 {
			_, _ = w.Write([]byte(`{"hits":[]}`))
			return
		}
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(429)
	}))
	defer server.Close()
	c := Client{http: server.Client(), base: server.URL}
	cache := memoryCache{}
	for range 2 {
		r := c.Lookup(t.Context(), Track{Title: "Absent"}, cache, true, nil)
		if !errors.Is(r.Err, ErrMissing) || count != 1 {
			t.Fatal(r, count)
		}
	}
	for range 2 {
		r := c.Lookup(t.Context(), Track{Title: "Limited"}, cache, true, nil)
		if !errors.Is(r.Err, ErrLimited) || count != 2 {
			t.Fatal(r, count)
		}
	}
}
