// SPDX-License-Identifier: Unlicense OR MIT

package storage

import (
	"context"
	"errors"
	"log"
	"os"
	"sync"
	"time"

	"komarugram/internal/keylock"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/security"
)

// Policy is the policy the settings r set.
func Policy(r preferences.MediaRules) model.StoragePolicy {
	var p model.StoragePolicy
	for i, days := range r.Days() {
		p.Keep[i] = model.KeepMedia(*days)
	}
	switch {
	case r.MaxGB == preferences.MediaNoLimit:
		p.Limit = model.NoMediaLimit
	case r.MaxGB > 0:
		p.Limit = int64(r.MaxGB) << 30
	}
	return p
}

// AutoPolicy is which media the settings a download on their own.
func AutoPolicy(a preferences.AutoDownload) model.AutoPolicy {
	var p model.AutoPolicy
	for i, r := range a.Rules() {
		limit := r.LimitMB
		if limit == 0 {
			limit = preferences.AutoLimitDefault
		}
		p[i] = model.AutoRule{Photos: !r.NoPhotos, GIFs: !r.NoGIFs, Videos: r.Videos, Files: r.Files, Limit: int64(limit) << 20}
	}
	return p
}

// sweepEvery is how long an account's media go between the times what is not
// to be kept is looked for: the ages are of days.
const sweepEvery = 6 * time.Hour

// Sweeper removes from the caches of all accounts, running or not, what the
// policy says (historycache.Sweep), one at a time.
type Sweeper struct {
	mu    sync.Mutex
	swept map[string]time.Time
}

// Sweep does the accounts not done for sweepEvery at now, or all of them.
// Those locked, busy or without a cache wait for the next time.
func (s *Sweeper) Sweep(ctx context.Context, all bool, now time.Time, policy model.StoragePolicy, p *security.Manager, locks *keylock.Locks, sources func() []Source) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.swept == nil {
		s.swept = map[string]time.Time{}
	}
	for _, src := range sources() {
		if ctx.Err() != nil {
			return
		}
		if at, ok := s.swept[src.ID]; ok && !all && now.Sub(at) < sweepEvery {
			continue
		}
		func() {
			defer locks.Lock(src.ID)()
			src, ok := current(sources, src.ID)
			if !ok {
				return
			}
			var gone model.StorageAmount
			err := src.cleanup(ctx, p, true, func(c *historycache.Cache) (err error) {
				gone, err = c.Sweep(ctx, policy, now)
				return err
			})
			if errors.Is(err, os.ErrNotExist) {
				// Signed in to and not opened yet.
				return
			}
			if errors.Is(err, historycache.ErrBusy) {
				return
			}
			s.swept[src.ID] = now
			if err != nil {
				log.Printf("storage: account %s: remove media not used for long: %v", src.ID, err)
			}
			if gone.Count > 0 {
				log.Printf("storage: account %s: %d media not used for long removed, %d bytes", src.ID, gone.Count, gone.Bytes)
			}
		}()
	}
}

// SetException keeps the media of a chat of account for keep, over the rule
// of its type; keep nil goes back to the rule.
func SetException(ctx context.Context, account string, chat int64, keep *model.KeepMedia, p *security.Manager, locks *keylock.Locks, sources func() []Source) error {
	defer locks.Lock(account)()
	src, ok := current(sources, account)
	if !ok {
		return historycache.ErrBusy
	}
	return src.cleanup(ctx, p, true, func(c *historycache.Cache) error { return c.SetException(ctx, chat, keep) })
}
