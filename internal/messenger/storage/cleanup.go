// SPDX-License-Identifier: Unlicense OR MIT

package storage

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"komarugram/internal/diskspace"
	"komarugram/internal/keylock"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/security"
	"komarugram/pkg/miniapp"
)

// cleanup works on the cache of the account, or plans to. It is ErrBusy while
// another process has the account.
func (s Source) cleanup(ctx context.Context, p *security.Manager, write bool, fn func(*historycache.Cache) error) error {
	if s.Cache == nil && s.Hold != nil {
		release, err := s.Hold(ctx)
		if err != nil {
			return historycache.ErrBusy
		}
		defer release()
	}
	return s.open(p, write, fn)
}

// open calls fn with the cache of the account, opened for it unless the
// account runs.
func (s Source) open(p *security.Manager, write bool, fn func(*historycache.Cache) error) error {
	if s.Locked || p != nil && p.State().Busy {
		return historycache.ErrBusy
	}
	if s.Cache != nil {
		return fn(s.Cache)
	}
	return historycache.OfflineCleanup(s.History, s.Media, s.ID, p, write, fn)
}

// PlanCleanup binds confirmation to the original sessions. Reopening,
// removing or locking an account between the two passes skips its work. Each
// account is worked on under its lock, by its id: the others open, and
// connect again, meanwhile.
func PlanCleanup(ctx context.Context, req model.CleanupRequest, p *security.Manager, locks *keylock.Locks, sources func() []Source) model.CleanupPlan {
	type job struct {
		source Source
		plan   *historycache.Cleanup
	}
	jobs := map[string]job{}
	var total model.CleanupPlan
	for _, s := range sources() {
		if _, ok := req.Accounts[s.ID]; !ok || ctx.Err() != nil {
			continue
		}
		func() {
			defer locks.Lock(s.ID)()
			s, ok := current(sources, s.ID)
			if !ok {
				return
			}
			if s.Activity == nil {
				s.Activity = new(model.MediaActivity)
			}
			err := s.cleanup(ctx, p, false, func(c *historycache.Cache) error {
				plan, err := c.PlanCleanup(ctx, req, s.Activity, &total)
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
	total.Run = func(ctx context.Context, include bool, progress func(int64)) model.CleanupResult {
		result := model.CleanupResult{Partial: total.Partial}
		for _, s := range sources() {
			j, ok := jobs[s.ID]
			if !ok || ctx.Err() != nil {
				continue
			}
			func() {
				defer locks.Lock(s.ID)()
				s, ok := current(sources, s.ID)
				if !ok || s.Cache != j.source.Cache || s.History != j.source.History || s.Media != j.source.Media || ctx.Err() != nil {
					return
				}
				delete(jobs, s.ID)
				before := result.Removed.Count
				err := s.cleanup(ctx, p, true, func(c *historycache.Cache) error {
					return c.RunCleanup(ctx, j.plan, j.source.Activity, include, diskspace.Allocated, progress, &result)
				})
				if err != nil {
					result.Partial = true
				}
				if result.Removed.Count > before && s.Invalidate != nil {
					s.Invalidate()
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

// current is the source of the account id as it is now: under its lock, a
// session opened while the lock was waited for is seen.
func current(sources func() []Source, id string) (Source, bool) {
	for _, s := range sources() {
		if s.ID == id {
			return s, true
		}
	}
	return Source{}, false
}

// Details reads the names and previews of a page of cached media from what
// the accounts keep, each under its lock.
func Details(ctx context.Context, keys []model.StorageKey, p *security.Manager, locks *keylock.Locks, sources func() []Source) map[model.StorageKey]model.StorageDetail {
	out := make(map[model.StorageKey]model.StorageDetail)
	accounts := map[string][]model.StorageKey{}
	for _, k := range keys {
		accounts[k.Account] = append(accounts[k.Account], k)
	}
	for id, page := range accounts {
		func() {
			defer locks.Lock(id)()
			s, ok := current(sources, id)
			if !ok || ctx.Err() != nil {
				return
			}
			_ = s.open(p, false, func(c *historycache.Cache) error { return c.StorageDetails(ctx, page, out) })
		}()
	}
	return out
}

// ClearProfile is independent of media cleanup. Only the browser owner
// knows which of its directories can go and which are still in use.
func ClearProfile(ctx context.Context, sh model.StorageShare, sources []Source) model.CleanupResult {
	failure := model.CleanupResult{Partial: true}
	if sh.Kind != model.ShareMiniApps {
		return failure
	}
	found := false
	for _, s := range sources {
		// The directory of an account that is here is not one Mini App's,
		// nor of an account that is gone.
		if sh.Legacy && strings.EqualFold(profileDir(s.ID), sh.App) || sh.Gone && strings.EqualFold(profileDir(s.ID), sh.Account) {
			return failure
		}
		if sh.Account == s.ID && !s.Locked {
			found = true
		}
	}
	if !sh.Legacy && !sh.Sites && !sh.Gone && !found {
		return failure
	}
	root := profileRoot()
	if root == "" {
		return failure
	}
	if sh.Gone {
		n, err := clearAccountProfiles(ctx, root, sh.Account)
		return cleared(ctx, n, err)
	}
	profile := miniapp.Profile{Root: root, Account: sh.Account, App: sh.App, Storage: miniapp.PerApp}
	name := profile.App
	switch {
	case sh.Sites:
		profile.Storage = miniapp.Sites
		name = "of the sites shown in the window, " + name
	case sh.App == "":
		profile.Storage = miniapp.Shared
		name = "shared by the account's Mini Apps"
	case sh.Legacy:
		name += ", of an earlier version"
	}
	places := profile.Places(sh.Legacy)
	log.Printf("storage: clear the browser profile %s, account %q, in %d places", name, sh.Account, len(places))
	for _, p := range places {
		log.Printf("storage:   %v", p)
	}
	n, err := profile.Clear(ctx, sh.Legacy, diskspace.Allocated)
	if err != nil {
		log.Printf("storage: the browser profile %s was not cleared, %d bytes freed: %v", name, n, err)
	} else {
		log.Printf("storage: the browser profile %s is cleared, %d bytes freed", name, n)
	}
	return cleared(ctx, n, err)
}

// cleared is what the clearing of a profile, which freed n bytes, tells the
// user.
func cleared(ctx context.Context, n int64, err error) model.CleanupResult {
	if err == nil {
		return model.CleanupResult{Freed: n, Removed: model.StorageAmount{Bytes: n, Count: 1}}
	}
	// What went before the failure, of a profile in several places.
	failure := model.CleanupResult{Partial: true, Freed: n, Cancelled: ctx.Err() != nil}
	if !errors.Is(err, miniapp.ErrProfileBusy) && !failure.Cancelled {
		failure.Err = err
	}
	return failure
}

// profileRoot is where the browser profiles are kept (ui.MiniAppRoot).
func profileRoot() string {
	base, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "komarugram-go", "miniapp")
}

func clearAccountProfiles(ctx context.Context, root, account string) (int64, error) {
	n, err := miniapp.ClearAccount(ctx, root, account, diskspace.Allocated)
	switch {
	case err != nil:
		log.Printf("storage: the browser profiles of account %q, which is gone, were not cleared, %d bytes freed: %v", account, n, err)
	case n > 0:
		log.Printf("storage: the browser profiles of account %q, which is gone, are cleared, %d bytes freed", account, n)
	}
	return n, err
}

// leaveWait is how long the browsers of an account that is left are waited
// for to close.
const leaveWait = 15 * time.Second

// LeaveAccount removes the browser profiles of an account logged out of,
// whose Mini Apps and sites would stay signed in. Their windows close with
// the account's: a browser that takes its time to quit is waited for. What
// stays is listed in Storage Usage, to be cleared there.
func LeaveAccount(ctx context.Context, account string) error {
	root := profileRoot()
	if root == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, leaveWait)
	defer cancel()
	for {
		_, err := miniapp.ClearAccount(ctx, root, account, diskspace.Allocated)
		if !errors.Is(err, miniapp.ErrProfileBusy) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(300 * time.Millisecond):
		}
	}
}
