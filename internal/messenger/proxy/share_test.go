// SPDX-License-Identifier: Unlicense OR MIT

package proxy

import (
	"path/filepath"
	"testing"
)

// The proxies one client adds, chooses and removes are the other's, which
// writes none of them over.
func TestSharedListFollowsTheOther(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proxies.json")
	open := func() *Store {
		s := NewStore(path, nil)
		s.Share()
		if err := s.Load(); err != nil {
			t.Fatal(err)
		}
		if err := s.Persist(); err != nil {
			t.Fatal(err)
		}
		return s
	}
	one, two := open(), open()
	first := Proxy{Kind: SOCKS5, Host: "one.example", Port: 1080}
	second := Proxy{Kind: SOCKS5, Host: "two.example", Port: 1080}
	if err := one.Add(first); err != nil {
		t.Fatal(err)
	}
	told := 0
	two.Subscribe(func() { told++ })
	two.look()
	if two.ActiveID() != first.ID() || told != 1 {
		t.Fatalf("%q in use, told %d times", two.ActiveID(), told)
	}
	if err := two.Add(second); err != nil {
		t.Fatal(err)
	}
	if err := one.Select(first.ID()); err != nil {
		t.Fatal(err)
	}
	if n := len(one.List()); n != 2 {
		t.Fatalf("%d proxies, want 2", n)
	}
	if err := one.Remove(first.ID()); err != nil {
		t.Fatal(err)
	}
	if err := one.Remove(second.ID()); err != nil {
		t.Fatal(err)
	}
	two.look()
	if len(two.List()) != 0 || two.ActiveID() != DirectID {
		t.Errorf("%v with %q in use, want none", two.List(), two.ActiveID())
	}
}
