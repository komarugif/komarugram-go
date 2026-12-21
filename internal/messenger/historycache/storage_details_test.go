// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"bytes"
	"path/filepath"
	"testing"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/security"
)

func TestBrowseAndClearObject(t *testing.T) {
	c := keepCache(t)
	ctx := t.Context()
	waitRefs(t, c)
	m := withMedia(3, 1, "first", "photo/7")
	m.Media.FileName = "Harbor.jpg"
	if err := c.SaveMessages(ctx, []model.Message{m, withMedia(4, 2, "shared", "photo/7"), withMedia(3, 3, "other", "photo/8")}); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"photo/7/", "photo/7/s", "photo/8/s"} {
		if err := c.SaveMedia(ctx, key, []byte("abc")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.db.Exec("UPDATE media SET used=1"); err != nil {
		t.Fatal(err)
	}
	a := model.AccountStorage{ID: "a"}
	if err := c.Storage(ctx, &a); err != nil {
		t.Fatal(err)
	}
	snap := model.StorageSnapshot{Accounts: []model.AccountStorage{a}}
	list := snap.StorageList(ctx, model.TabMedia, "a", false, &model.ChatStorage{Account: "a", ID: 3})
	if len(list) != 2 || list[0].Bytes != 6 || list[0].Key.Object != "photo/7" || len(list[0].Chats) != 2 {
		t.Fatal(list)
	}
	key := list[0].Key
	out := map[model.StorageKey]model.StorageDetail{}
	if err := c.StorageDetails(ctx, []model.StorageKey{key}, out); err != nil || out[key].Name != "Harbor.jpg" || string(out[key].Preview) != "abc" {
		t.Fatal(out, err)
	}
	var used int64
	if err := c.db.QueryRow("SELECT max(used) FROM media").Scan(&used); err != nil || used != 1 {
		t.Fatal("browsing marked media used", err, used)
	}
	var activity model.MediaActivity
	for _, chatOnly := range []bool{true, false} {
		req := cleanupRequest(nil)
		req.Objects = map[model.StorageKey]bool{key: true}
		if chatOnly {
			req.Accounts["a"] = map[int64]bool{3: true}
		}
		var total model.CleanupPlan
		plan, err := c.PlanCleanup(ctx, req, &activity, &total)
		if err != nil {
			t.Fatal(err)
		}
		if chatOnly {
			if total.Shared != 6 || total.Ordinary.Count != 0 {
				t.Fatal(total)
			}
			continue
		}
		if total.Ordinary.Count != 1 || total.Ordinary.Bytes != 6 {
			t.Fatal(total)
		}
		var r model.CleanupResult
		if err := c.RunCleanup(ctx, plan, &activity, false, fileSize, nil, &r); err != nil || r.Removed != total.Ordinary {
			t.Fatal(r, err)
		}
	}
	var keyLeft string
	if err := c.db.QueryRow("SELECT group_concat(key) FROM media").Scan(&keyLeft); err != nil || keyLeft != "photo/8/s" {
		t.Fatal(keyLeft, err)
	}
}

func TestOfflineSealedPreview(t *testing.T) {
	dir := t.TempDir()
	p, err := security.OpenPath(filepath.Join(dir, "security"), new(fakeTPM))
	if err != nil {
		t.Fatal(err)
	}
	c := openProtected(t, dir, p)
	data := seedKeptFiles(t, c)
	if err := p.Enable(t.Context(), "test"); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	key := model.StorageKey{Account: c.account, Object: "photo/50"}
	out := map[model.StorageKey]model.StorageDetail{}
	err = OfflineCleanup(c.path, c.mediaDir, c.account, p, false, func(c *Cache) error { return c.StorageDetails(t.Context(), []model.StorageKey{key}, out) })
	if err != nil || !bytes.Equal(data, out[key].Preview) {
		t.Fatal(len(out[key].Preview), err)
	}
}
