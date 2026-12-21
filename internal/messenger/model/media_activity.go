// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"sync"
	"sync/atomic"
)

// MediaActivity is shared by the windows of one account. A lease covers
// every rendition. Managers check the revision before drawing their next frame.
type MediaActivity struct {
	mu       sync.Mutex
	leases   map[string]int
	cleared  map[string]uint64
	revision atomic.Uint64
}

func (a *MediaActivity) Hold(key string) func() {
	id := MediaObject(key)
	a.mu.Lock()
	if a.leases == nil {
		a.leases = map[string]int{}
	}
	a.leases[id]++
	a.mu.Unlock()
	return sync.OnceFunc(func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.leases[id]--
		if a.leases[id] == 0 {
			delete(a.leases, id)
		}
	})
}
func (a *MediaActivity) Busy(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.leases[id] > 0
}

// Clear serializes the final lease check and commit with new readers.
func (a *MediaActivity) Clear(ids []string, commit func([]string) error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	keep := ids[:0]
	for _, id := range ids {
		if a.leases[id] == 0 {
			keep = append(keep, id)
		}
	}
	if len(keep) == 0 {
		return nil
	}
	if err := commit(keep); err != nil {
		return err
	}
	if a.cleared == nil {
		a.cleared = map[string]uint64{}
	}
	rev := a.revision.Add(1)
	for _, id := range keep {
		a.cleared[id] = rev
	}
	return nil
}
func (a *MediaActivity) Revision() uint64 { return a.revision.Load() }
func (a *MediaActivity) Cleared(key string, after uint64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cleared[MediaObject(key)] > after
}

type MediaActivitySource interface{ MediaActivity() *MediaActivity }

type downloadTicket struct {
	activity *MediaActivity
	revision uint64
}

// DownloadContext keeps the revision from when the work was queued,
// including time spent waiting for a download slot.
func (a *MediaActivity) DownloadContext(ctx context.Context) context.Context {
	if ticket, ok := ctx.Value(downloadTicket{}).(downloadTicket); ok && ticket.activity == a {
		return ctx
	}
	return context.WithValue(ctx, downloadTicket{}, downloadTicket{a, a.Revision()})
}
func ClearedDuringDownload(ctx context.Context, key string) bool {
	ticket, ok := ctx.Value(downloadTicket{}).(downloadTicket)
	return ok && ticket.activity.Revision() != ticket.revision && ticket.activity.Cleared(key, ticket.revision)
}
