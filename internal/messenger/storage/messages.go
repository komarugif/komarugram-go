// SPDX-License-Identifier: Unlicense OR MIT

package storage

import (
	"context"
	"errors"
	"log"
	"time"

	"komarugram/internal/diskspace"
	"komarugram/internal/keylock"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/security"
)

// PlanMessages plans clearing messages of the accounts req names, as
// PlanCleanup does media: each account under its lock, bound to the session it
// was planned in.
func PlanMessages(ctx context.Context, req model.MessagesRequest, now time.Time, p *security.Manager, locks *keylock.Locks, sources func() []Source) model.MessagesPlan {
	type job struct {
		source Source
		plan   *historycache.ClearedMessages
	}
	jobs := map[string]job{}
	var total model.MessagesPlan
	var before time.Time
	if req.Days > 0 {
		before = now.AddDate(0, 0, -req.Days)
	}
	for _, s := range sources() {
		chats, ok := req.Accounts[s.ID]
		if !ok || ctx.Err() != nil {
			continue
		}
		func() {
			defer locks.Lock(s.ID)()
			s, ok := current(sources, s.ID)
			if !ok {
				return
			}
			err := s.cleanup(ctx, p, false, func(c *historycache.Cache) error {
				plan, err := c.PlanMessages(ctx, chats, before, &total)
				if err == nil {
					jobs[s.ID] = job{s, plan}
				}
				return err
			})
			if err != nil {
				total.Partial = true
			}
		}()
	}
	total.Partial = total.Partial || len(jobs) != len(req.Accounts)
	partial := total.Partial
	total.Run = func(ctx context.Context, progress func(int64)) model.CleanupResult {
		result := model.CleanupResult{Partial: partial}
		for _, s := range sources() {
			j, ok := jobs[s.ID]
			if !ok || ctx.Err() != nil {
				continue
			}
			func() {
				defer locks.Lock(s.ID)()
				s, ok := current(sources, s.ID)
				if !ok || s.Cache != j.source.Cache || s.History != j.source.History || ctx.Err() != nil {
					return
				}
				delete(jobs, s.ID)
				before := result.Removed
				err := s.cleanup(ctx, p, true, func(c *historycache.Cache) error {
					return c.RunMessages(ctx, j.plan, diskspace.Allocated, progress, s.MessagesCleared, &result)
				})
				if err != nil {
					result.Partial = true
					if !errors.Is(err, context.Canceled) {
						log.Printf("storage: account %s: clear messages: %v", s.ID, err)
					}
				}
				if n := result.Removed.Count - before.Count; n > 0 {
					log.Printf("storage: account %s: %d messages cleared, %d bytes", s.ID, n, result.Removed.Bytes-before.Bytes)
				}
			}()
		}
		result.Cancelled = ctx.Err() != nil
		result.Partial = result.Partial || len(jobs) > 0
		result.Freed = max(result.Freed, 0)
		return result
	}
	return total
}
