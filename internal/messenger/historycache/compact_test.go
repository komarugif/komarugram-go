// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"errors"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

// While the cache is compacted, held for seconds, what a window reads in a
// frame returns at once, and what it sets does not wait: the window hung
// for the whole compaction.
func TestFrameReadsDoNotWaitForCompaction(t *testing.T) {
	c := openProtected(t, t.TempDir(), nil)
	defer c.Close()
	ctx := context.Background()
	env := model.RenderEnvironment{WidthPx: 500, ScaleMilli: 1000}
	c.mu.Lock()
	c.setCompaction(func(s *model.Compaction) { s.Running = true })
	held := true
	release := func() {
		if held {
			held = false
			c.setCompaction(func(s *model.Compaction) { s.Running = false })
			c.mu.Unlock()
		}
	}
	defer release()
	reads := map[string]func() error{
		"Layouts":         func() error { _, err := c.Layouts(ctx, 1, env); return err },
		"Reserve":         func() error { _, err := c.Reserve(ctx, 1, 0, env, 1, 10); return err },
		"Profiled":        func() error { _, err := c.Profiled(ctx, 1, env, 1); return err },
		"ProfilesBetween": func() error { _, err := c.ProfilesBetween(ctx, 1, env, 1, 1, 10); return err },
		"SetKeep":         func() error { c.SetKeep(true, true); return ErrBusy },
	}
	for name, read := range reads {
		done := make(chan error, 1)
		go func() { done <- read() }()
		select {
		case err := <-done:
			if !errors.Is(err, ErrBusy) {
				t.Errorf("%s: %v, want ErrBusy", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s waits for the compaction", name)
		}
	}
	release()
	if _, err := c.Layouts(ctx, 1, env); err != nil {
		t.Fatal("after the compaction:", err)
	}
	if !c.KeepsDeleted() {
		t.Fatal("SetKeep lost")
	}
}
