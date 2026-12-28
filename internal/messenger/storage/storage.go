// SPDX-License-Identifier: Unlicense OR MIT

// Package storage inventories local data without starting account sessions.
package storage

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"komarugram/internal/diskspace"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/security"
	"komarugram/pkg/miniapp"
)

type Source struct {
	Activity   *model.MediaActivity
	Invalidate func()
	// MessagesCleared is told of a chat whose messages were cleared, nil for
	// an account that is not running.
	MessagesCleared          func(chat int64)
	ID, Name, History, Media string
	Cache                    *historycache.Cache
	Locked                   bool
	// Hold takes the account for this process while its cache is worked on
	// without the account running (account.Manager.Hold).
	Hold func(context.Context) (release func(), err error)
}

type Service struct{ generation atomic.Uint64 }

func (s *Service) Scan(ctx context.Context, sources []Source, p *security.Manager) model.StorageSnapshot {
	snap := model.StorageSnapshot{Generation: s.generation.Add(1)}
	roots := []string{}
	for _, dir := range []func() (string, error){os.UserConfigDir, os.UserCacheDir} {
		base, err := dir()
		if err != nil {
			snap.Partial = true
			continue
		}
		roots = append(roots, filepath.Join(base, "komarugram-go"))
	}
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
		// The bots of the account's Mini App profiles, for their names.
		for _, root := range roots {
			for _, profiles := range miniapp.Roots(filepath.Join(root, "miniapp")) {
				entries, _ := os.ReadDir(filepath.Join(profiles, "apps", profileDir(a.ID)))
				for _, e := range entries {
					if id, err := strconv.ParseInt(e.Name(), 10, 64); err == nil && e.IsDir() {
						if a.Names == nil {
							a.Names = map[int64]string{}
						}
						a.Names[id] = ""
					}
				}
			}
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
	inventory(ctx, &snap, roots, owners)
	for i := range snap.Shares {
		sh := &snap.Shares[i]
		if sh.Kind != model.ShareMiniApps || sh.Legacy || sh.Sites || sh.Gone {
			continue
		}
		id, err := strconv.ParseInt(sh.App, 10, 64)
		if err != nil {
			continue
		}
		for _, a := range snap.Accounts {
			if a.ID == sh.Account {
				sh.Name = a.Names[id]
			}
		}
	}
	return snap
}

// shareKey is a part of the shared data, as share tells it.
type shareKey struct {
	kind         model.StorageShareKind
	account, app string
	legacy       bool
	sites, gone  bool
}

// profileDir is the name pkg/miniapp gives an account's directory of
// profiles: an empty id, as the demo's, is "default".
func profileDir(id string) string {
	if id == "" {
		return "default"
	}
	return id
}

// share tells whose a file of the shared data is, by its path inside one
// of the application's roots, in either: the configuration's and the
// cache's hold different names. accounts are the ids of the accounts by
// the names of their directories of profiles, and legacy tells whether a
// directory of miniapp/apps is a Mini App's own profile.
func share(rel string, accounts map[string]string, legacy func(dir string) bool) shareKey {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	switch parts[0] {
	case "miniapp":
		// miniapp/apps/<account>/<app>/…, miniapp/shared/<account>/…,
		// miniapp/sites/<engine>/…; of earlier versions,
		// miniapp/apps/<app>/… for every account, told from the directory
		// of an account that is gone by what is in it.
		k := shareKey{kind: model.ShareMiniApps}
		account, known := "", false
		if len(parts) >= 3 {
			account, known = accounts[parts[2]]
		}
		switch {
		case len(parts) >= 4 && parts[1] == "sites":
			k.app, k.sites = parts[2], true
		case len(parts) >= 4 && parts[1] == "shared" && known:
			k.account = account
		case len(parts) >= 5 && parts[1] == "apps" && known:
			k.account, k.app = account, parts[3]
		case len(parts) >= 4 && (parts[1] == "shared" || parts[1] == "apps" && !known && !legacy(parts[2])):
			k.account, k.gone = parts[2], true
		case len(parts) >= 4 && parts[1] == "apps":
			k.app, k.legacy = parts[2], true
		}
		return k
	case "wasm-cache":
		return shareKey{kind: model.ShareDecoders}
	case "emoji":
		return shareKey{kind: model.ShareEmoji}
	case "fonts":
		return shareKey{kind: model.ShareFonts}
	case "language":
		return shareKey{kind: model.ShareLanguages}
	case "wallpapers":
		return shareKey{kind: model.ShareWallpapers}
	case "crashes":
		return shareKey{kind: model.ShareCrashes}
	}
	if len(parts) == 1 {
		name := parts[0]
		switch {
		case strings.HasSuffix(name, ".wasm") || strings.HasSuffix(name, ".wasm.zst"):
			return shareKey{kind: model.ShareDecoders}
		case name == "settings.json" || name == "proxies.json" || name == "security.json" || name == "wasm-cache.key" || strings.HasPrefix(name, "accounts.db"):
			return shareKey{kind: model.ShareSettings}
		}
	}
	return shareKey{kind: model.ShareOther}
}

// Walk only owned roots, never following links into downloads or other apps.
func inventory(ctx context.Context, s *model.StorageSnapshot, roots []string, owners map[string]*model.AccountStorage) {
	volumes := map[string]int{}
	seen := map[string]bool{}
	shares := map[shareKey]int64{}
	accounts := map[string]string{}
	for _, a := range owners {
		accounts[profileDir(a.ID)] = a.ID
	}
	// A browser run by snap keeps its profiles among the snap's own files:
	// they are the application's as those of root's miniapp are.
	type place struct{ dir, as string }
	var places []place
	for _, root := range roots {
		places = append(places, place{root, "."})
		for _, dir := range miniapp.Roots(filepath.Join(root, "miniapp"))[1:] {
			// Chromium's caches are in the application's own cache
			// directory, counted with it.
			if slices.ContainsFunc(roots, func(r string) bool { return strings.HasPrefix(dir, r+string(filepath.Separator)) }) {
				continue
			}
			places = append(places, place{dir, "miniapp"})
		}
	}
	// Told once for a directory, in any of the places.
	old := map[string]bool{}
	legacy := func(name string) bool {
		is, known := old[name]
		if !known {
			for _, p := range places {
				dir := p.dir
				if p.as == "." {
					dir = filepath.Join(dir, "miniapp")
				}
				is = is || miniapp.IsProfile(filepath.Join(dir, "apps", name))
			}
			old[name] = is
		}
		return is
	}
	for _, p := range places {
		root := p.dir
		if seen[root] {
			continue
		}
		seen[root] = true
		if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
			continue
		}
		id, total, free := diskspace.Volume(root)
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
			n, estimated := diskspace.Allocated(path, info)
			v.Used += n
			v.Estimated = v.Estimated || estimated
			for dir, a := range owners {
				if dir != "" && strings.HasPrefix(path, dir+string(filepath.Separator)) {
					a.Footprint += n
					return nil
				}
			}
			s.Shared += n
			if rel, err := filepath.Rel(root, path); err == nil {
				shares[share(filepath.Join(p.as, rel), accounts, legacy)] += n
			} else {
				shares[shareKey{}] += n
			}
			return nil
		})
		if err != nil {
			s.Partial = true
		}
	}
	for k, n := range shares {
		s.Shares = append(s.Shares, model.StorageShare{Kind: k.kind, Account: k.account, App: k.app, Legacy: k.legacy, Sites: k.sites, Gone: k.gone, Bytes: n})
	}
	slices.SortFunc(s.Shares, func(a, b model.StorageShare) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Kind, b.Kind), strings.Compare(a.Account, b.Account), strings.Compare(a.App, b.App))
	})
}
