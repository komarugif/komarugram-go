// SPDX-License-Identifier: Unlicense OR MIT

// Package storage inventories local data without starting account sessions.
package storage

import (
	"context"
	"errors"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/security"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

type Source struct {
	ID, Name, History, Media string
	Cache                    *historycache.Cache
	Locked                   bool
}

type Service struct{ generation atomic.Uint64 }

func (s *Service) Scan(ctx context.Context, sources []Source, p *security.Manager) model.StorageSnapshot {
	snap := model.StorageSnapshot{Generation: s.generation.Add(1)}
	owners := map[string]*model.AccountStorage{}
	snap.Accounts = make([]model.AccountStorage, len(sources))
	for i, src := range sources {
		if ctx.Err() != nil {
			return snap
		}
		a := &snap.Accounts[i]
		a.ID, a.Name, a.Locked = src.ID, src.Name, src.Locked
		owners[filepath.Dir(src.History)] = a
		owners[src.Media] = a
		if a.Locked {
			continue
		}
		var err error
		if src.Cache != nil {
			err = src.Cache.Storage(ctx, a)
		} else {
			err = historycache.OfflineStorage(ctx, src.History, p, a)
		}
		if err != nil {
			a.Failed = true
			snap.Partial = true
		}
	}
	roots := []string{}
	for _, dir := range []func() (string, error){os.UserConfigDir, os.UserCacheDir} {
		base, err := dir()
		if err != nil {
			snap.Partial = true
			continue
		}
		roots = append(roots, filepath.Join(base, "komarugram-go"))
	}
	inventory(ctx, &snap, roots, owners)
	return snap
}

// Walk only owned roots, never following links into downloads or other apps.
func inventory(ctx context.Context, s *model.StorageSnapshot, roots []string, owners map[string]*model.AccountStorage) {
	volumes := map[string]int{}
	seen := map[string]bool{}
	for _, root := range roots {
		if seen[root] {
			continue
		}
		seen[root] = true
		if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
			continue
		}
		id, total, free := volume(root)
		if id == "" {
			id = root
		}
		i, ok := volumes[id]
		if !ok {
			i = len(s.Volumes)
			volumes[id] = i
			s.Volumes = append(s.Volumes, model.StorageVolume{Path: root, Capacity: total, Free: free})
		}
		v := &s.Volumes[i]
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				s.Partial = true
				return nil
			}
			if d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				s.Partial = true
				return nil
			}
			n, estimated := allocated(path, info)
			v.Used += n
			v.Estimated = v.Estimated || estimated
			for dir, a := range owners {
				if dir != "" && strings.HasPrefix(path, dir+string(filepath.Separator)) {
					a.Footprint += n
					return nil
				}
			}
			s.Shared += n
			return nil
		})
		if err != nil {
			s.Partial = true
		}
	}
}
