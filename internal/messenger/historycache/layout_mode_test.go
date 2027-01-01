// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

// The layouts and the places chats were left at stay while the layout of
// messages is the same, over a restart too, and go once it changes.
func TestKeepLayouts(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "h.db")
	open := func() *Cache {
		c, err := Open(path, "a", nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	env := model.RenderEnvironment{WidthPx: 500, ScaleMilli: 1000}
	save := func(c *Cache) {
		t.Helper()
		l := model.MessageLayout{Key: model.MessageKey{AccountID: "a", ChatID: 7, MessageID: 3}, Environment: env, ContentRevision: 1, HeightPx: 40, Profile: []byte{4, 1}}
		if err := c.SaveView(ctx, model.Viewport{AccountID: "a", ChatID: 7, AnchorMessageID: 3, AnchorOffsetPx: 12, UpdatedAt: time.Now()}, []model.MessageLayout{l}); err != nil {
			t.Fatal(err)
		}
	}
	kept := func(c *Cache) (heights, profiles int, view bool) {
		t.Helper()
		ls, err := c.Layouts(ctx, 7, env)
		if err != nil {
			t.Fatal(err)
		}
		ps, err := c.Profiles(ctx, 7, env)
		if err != nil {
			t.Fatal(err)
		}
		var v model.Viewport
		if view, err = c.Get(ctx, viewportKey(7), &v); err != nil {
			t.Fatal(err)
		}
		return len(ls), len(ps), view
	}
	keep := func(c *Cache, plain, want bool) {
		t.Helper()
		if changed, err := c.KeepLayouts(ctx, plain); err != nil || changed != want {
			t.Fatalf("KeepLayouts(%v) = %v, %v, want %v", plain, changed, err, want)
		}
	}
	c := open()
	save(c)
	keep(c, false, false)
	if h, p, v := kept(c); h != 1 || p != 1 || !v {
		t.Fatalf("bubbles kept as they were: %d heights, %d profiles, viewport %v", h, p, v)
	}
	keep(c, true, true)
	if h, p, v := kept(c); h != 0 || p != 0 || v {
		t.Fatalf("after the change: %d heights, %d profiles, viewport %v", h, p, v)
	}
	// The environments are made anew for what is saved from now on.
	save(c)
	c.Close()
	c = open()
	defer c.Close()
	keep(c, true, false)
	if h, p, v := kept(c); h != 1 || p != 1 || !v {
		t.Fatalf("plain over a restart: %d heights, %d profiles, viewport %v", h, p, v)
	}
	keep(c, false, true)
	if h, p, v := kept(c); h != 0 || p != 0 || v {
		t.Fatalf("back to bubbles: %d heights, %d profiles, viewport %v", h, p, v)
	}
}
