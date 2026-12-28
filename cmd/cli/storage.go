// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/storage"
	"komarugram/internal/messenger/tgstore"
)

// What the clients keep on the disk, as cmd/messenger tells of it and clears
// it: the account open here through its store, and the others held for as long
// as they are worked on, which an account of the running messenger is not.

var _ interface {
	model.StorageService
	model.StorageCleaner
	model.StorageKeeper
	model.MessagesCleaner
	model.ProfileCleaner
} = (*accounts)(nil)

// opened is the account open, with its store.
type opened struct {
	id    string
	store *tgstore.Store
	// changed has the client draw again.
	changed func()
}

func (h *accounts) sources() []storage.Source {
	open := h.opened.Load()
	names := map[string]string{}
	for _, a := range h.accounts() {
		names[a.ID] = a.Name
	}
	var out []storage.Source
	for _, a := range h.manager.Accounts() {
		s := storage.Source{ID: a.ID, Name: names[a.ID], History: a.HistoryPath(), Media: a.MediaPath(), Locked: h.locked(),
			Hold: func(ctx context.Context) (func(), error) { return h.manager.Hold(ctx, a) }}
		if open != nil && open.id == a.ID {
			s.Cache, s.Activity = open.store.Cache(), open.store.MediaActivity()
			s.Invalidate, s.MessagesCleared = open.changed, open.store.MessagesCleared
		}
		out = append(out, s)
	}
	return out
}

func (h *accounts) Storage(ctx context.Context, _ string) model.StorageSnapshot {
	return h.disk.Scan(ctx, h.sources(), h.protection)
}

func (h *accounts) PlanCleanup(ctx context.Context, req model.CleanupRequest) model.CleanupPlan {
	return storage.PlanCleanup(ctx, req, h.protection, &h.locks, h.sources)
}

func (h *accounts) PlanMessages(ctx context.Context, req model.MessagesRequest) model.MessagesPlan {
	return storage.PlanMessages(ctx, req, time.Now(), h.protection, &h.locks, h.sources)
}

func (h *accounts) SetStorageException(ctx context.Context, account string, chat int64, keep *model.KeepMedia) error {
	return storage.SetException(ctx, account, chat, keep, h.protection, &h.locks, h.sources)
}

func (h *accounts) ClearProfile(ctx context.Context, sh model.StorageShare) model.CleanupResult {
	return storage.ClearProfile(ctx, sh, h.sources())
}

func (h *accounts) ApplyStoragePolicy(ctx context.Context) { h.sweep(ctx, true) }

func (h *accounts) sweep(ctx context.Context, all bool) {
	policy := storage.Policy(h.prefs.Global().MediaRules)
	h.sweeper.Sweep(ctx, all, time.Now(), policy, h.protection, &h.locks, h.sources)
}

// keepStorage removes what the settings say is not to be kept, for as long as
// the client runs, as the messenger with windows does for the accounts it has.
func (h *accounts) keepStorage() {
	defer crash.Recover("remove media not used for long", nil)
	for {
		time.Sleep(2 * time.Minute)
		h.sweep(context.Background(), false)
	}
}
