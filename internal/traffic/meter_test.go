// SPDX-License-Identifier: Unlicense OR MIT

package traffic

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAccountPeriods(t *testing.T) {
	a, b, shared := t.TempDir(), t.TempDir(), t.TempDir()
	now := time.Now()
	open := func() (*Meter, func()) {
		m := New()
		stop := m.Start(shared)
		m.Register("a", a, now)
		m.Register("b", b, now)
		return m, stop
	}
	m, stop := open()
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() { m.Add("a", Counts{Files: {Received: 5}, Service: {Sent: 1}}) })
	}
	wg.Wait()
	m.Add("b", Counts{CDN: {Received: 10}})
	m.Add(Shared, Counts{Resources: {Received: 7}})
	stop()
	m, stop = open()
	if s := m.Snapshot("", true); s.Counts.Total() != (Bytes{Sent: 100, Received: 517}) || s.Shared.Received != 7 {
		t.Fatal(s)
	}
	later := now.Add(time.Hour)
	m.Reset("a", false, later)
	stop()
	m, stop = open()
	if s := m.Snapshot("a", false); !s.Since.Equal(later) || s.Counts != (Counts{}) {
		t.Fatal(s)
	}
	if s := m.Snapshot("", true); s.Counts.Total().Received != 17 || !s.Mixed {
		t.Fatal(s)
	}
	m.Remove("b")
	m.Add("b", Counts{Files: {Received: 99}})
	if !m.Snapshot("b", false).Missing || m.Snapshot("", true).Counts.Total().Received != 7 {
		t.Fatal("removed account still counted")
	}
	m.Reset("", true, later)
	stop()
	if s := m.Snapshot("", true); s.Counts != (Counts{}) || s.Mixed || !s.Since.Equal(later) {
		t.Fatal(s)
	}
}

func TestUnreadableStatistics(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "network.json")
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	m := New()
	m.Register("a", dir, time.Now())
	m.Add("a", Counts{Files: {Received: 1}})
	m.flush()
	if b, err := os.ReadFile(path); err != nil || string(b) != "broken" || !m.Snapshot("a", false).Unsaved {
		t.Fatal(string(b), err)
	}
}

type responseTransport struct{}

func (responseTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, ContentLength: 500, Body: io.NopCloser(strings.NewReader("download"))}, nil
}

func TestDownloadBytesRead(t *testing.T) {
	m := New()
	m.Register("a", "", time.Now())
	m.Register(Shared, "", time.Now())
	client := &http.Client{Transport: responseTransport{}}
	req, err := http.NewRequestWithContext(WithAccount(t.Context(), "a"), http.MethodGet, "https://example.org", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := m.do(client, req, Web)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.CopyN(io.Discard, resp.Body, 3); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if s := m.Snapshot("a", false); s.Counts != (Counts{Web: {Received: 3}}) {
		t.Fatal(s)
	}
	resp, err = m.do(client, req.WithContext(t.Context()), Resources)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if s := m.Snapshot("", true); s.Shared.Received != 8 || s.Counts.Total().Received != 11 {
		t.Fatal(s)
	}
}

// Two processes count for one account: neither loses what the other counted,
// and a reset of one is the other's too.
func TestSharedMetersAddUp(t *testing.T) {
	dir, now := t.TempDir(), time.Now()
	open := func() *Meter {
		m := New()
		m.Share()
		m.Register("a", dir, now)
		return m
	}
	one, two := open(), open()
	total := func(m *Meter) int64 { return m.Snapshot("a", false).Counts.Total().Received }
	one.Add("a", Counts{Files: {Received: 5}})
	one.flush()
	two.Add("a", Counts{Files: {Received: 7}})
	two.flush()
	one.flush()
	if total(one) != 12 || total(two) != 12 {
		t.Fatalf("%d and %d bytes, want 12", total(one), total(two))
	}
	later := now.Add(time.Hour)
	two.Reset("a", false, later)
	two.Add("a", Counts{Files: {Received: 1}})
	two.flush()
	one.Add("a", Counts{Files: {Received: 2}})
	one.flush()
	two.flush()
	if s := two.Snapshot("a", false); total(one) != 3 || total(two) != 3 || !s.Since.Equal(later) {
		t.Fatalf("after the reset %d and %d bytes since %v", total(one), total(two), s.Since)
	}
}
