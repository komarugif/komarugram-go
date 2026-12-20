// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/security"
)

func cleanupRequest(chats map[int64]bool) model.CleanupRequest {
	req := model.CleanupRequest{Accounts: map[string]map[int64]bool{"a": chats}}
	req.Categories[model.StoragePhotos] = true
	return req
}

func fileSize(_ string, s os.FileInfo) (int64, bool) { return s.Size(), true }

func TestCleanupScope(t *testing.T) {
	c := keepCache(t)
	ctx := context.Background()
	var activity model.MediaActivity
	msgs := []model.Message{withMedia(1, 1, "first", "photo/10"), withMedia(2, 2, "other", "photo/10"), withMedia(1, 3, "kept", "photo/30"), withMedia(1, 4, "clear", "photo/40"), withMedia(1, 5, "busy", "photo/50"), withMedia(2, 6, "mixed", "photo/30")}
	if err := c.SaveMessages(ctx, msgs); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MarkDeleted(ctx, 1, []int{3}, nil); err != nil {
		t.Fatal(err)
	}
	waitRefs(t, c)
	large := randomMedia(MediaChunk*2, 8)
	for _, key := range []string{"photo/10/", "photo/30/", "photo/40/", "photo/50/"} {
		if err := c.SaveMedia(ctx, key, large); err != nil {
			t.Fatal(err)
		}
		if err := c.SaveMedia(ctx, key+"s", []byte("tiny")); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.SaveLocalMedia(ctx, "photo/40/", []byte("local")); err != nil {
		t.Fatal(err)
	}
	one := int64(len(large) + 4)
	file, err := c.MediaFile(ctx, "photo/50/", int64(len(large)))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var totals model.CleanupPlan
	plan, err := c.PlanCleanup(ctx, cleanupRequest(map[int64]bool{1: true}), &activity, &totals)
	if err != nil || totals.Shared != 2*one || totals.Busy != one || totals.Ordinary.Bytes != one {
		t.Fatalf("%+v %v", totals, err)
	}
	late := activity.DownloadContext(ctx)
	var got model.CleanupResult
	if err := c.RunCleanup(ctx, plan, &activity, false, fileSize, nil, &got); err != nil || got.Partial || got.Removed.Bytes != one || got.Freed <= 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if err := c.SaveMedia(late, "photo/40/", large); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveMedia(late, "avatar/1/5", []byte("ok")); err != nil {
		t.Fatal(err)
	}
	if b, err := c.Media(ctx, "avatar/1/5"); err != nil || string(b) != "ok" {
		t.Fatal("unrelated download lost", err)
	}
	for _, key := range []string{"photo/40/", "photo/40/s"} {
		if b, err := c.Media(ctx, key); err != nil || len(b) != 0 {
			t.Fatalf("restored %s %d %v", key, len(b), err)
		}
	}
	if b, err := c.LocalMedia(ctx, "photo/40/"); err != nil || string(b) != "local" {
		t.Fatal("lost local media", err)
	}
	if _, ok, err := c.Message(ctx, 1, 4); err != nil || !ok {
		t.Fatal("missing history", err)
	}
	file.Close()
	for _, include := range []bool{false, true} {
		totals = model.CleanupPlan{}
		plan, err = c.PlanCleanup(ctx, cleanupRequest(map[int64]bool{1: true, 2: true}), &activity, &totals)
		if err != nil || totals.Protected.Bytes != one || totals.Shared != 0 {
			t.Fatalf("%+v %v", totals, err)
		}
		got = model.CleanupResult{}
		if err := c.RunCleanup(ctx, plan, &activity, include, fileSize, nil, &got); err != nil || got.Partial {
			t.Fatalf("%+v %v", got, err)
		}
		if b, err := c.Media(ctx, "photo/30/s"); err != nil || (len(b) == 0) != include {
			t.Fatalf("protected %v %v", include, err)
		}
	}
}

func TestCleanupRevalidation(t *testing.T) {
	c := keepCache(t)
	ctx := context.Background()
	waitRefs(t, c)
	var activity model.MediaActivity
	msgs := []model.Message{withMedia(1, 1, "first", "photo/1"), withMedia(1, 2, "playing", "photo/2"), withMedia(1, 3, "deleted later", "photo/3")}
	if err := c.SaveMessages(ctx, msgs); err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if err := c.SaveMedia(ctx, m.Media.ID, []byte("abc")); err != nil {
			t.Fatal(err)
		}
	}
	var total model.CleanupPlan
	plan, err := c.PlanCleanup(ctx, cleanupRequest(map[int64]bool{1: true}), &activity, &total)
	if err != nil || total.Ordinary.Count != 3 {
		t.Fatal(total, err)
	}
	if err := c.SaveMessages(ctx, []model.Message{withMedia(2, 4, "also here", "photo/1")}); err != nil {
		t.Fatal(err)
	}
	release := activity.Hold("photo/2/s")
	defer release()
	if _, err := c.MarkDeleted(ctx, 1, []int{3}, nil); err != nil {
		t.Fatal(err)
	}
	var result model.CleanupResult
	if err := c.RunCleanup(ctx, plan, &activity, true, fileSize, nil, &result); err != nil || !result.Partial || result.Removed.Count != 0 {
		t.Fatalf("%+v %v", result, err)
	}
}

func TestCleanupCancelAndResumeOffline(t *testing.T) {
	c := keepCache(t)
	waitRefs(t, c)
	for i := range 140 {
		if err := c.SaveMediaKind(t.Context(), fmt.Sprintf("photo/%d/s", i+1), []byte("item"), model.MediaPhoto); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	var activity model.MediaActivity
	for _, want := range []int64{128, 12} {
		ctx, cancel := context.WithCancel(t.Context())
		var total model.CleanupPlan
		var plan *Cleanup
		err := OfflineCleanup(c.path, "", "a", nil, false, func(c *Cache) error {
			var err error
			plan, err = c.PlanCleanup(ctx, cleanupRequest(nil), &activity, &total)
			return err
		})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		var result model.CleanupResult
		err = OfflineCleanup(c.path, "", "a", nil, true, func(c *Cache) error {
			return c.RunCleanup(ctx, plan, &activity, false, fileSize, func(n int64) {
				if n == 128 {
					cancel()
				}
			}, &result)
		})
		cancel()
		if want == 128 && !errors.Is(err, context.Canceled) || want == 12 && err != nil || result.Removed.Count != want {
			t.Fatalf("%+v %v", result, err)
		}
	}
}

func TestCleanupEncryptedOffline(t *testing.T) {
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
	if err := c.SaveMediaKind(t.Context(), "photo/85/", data, model.MediaPhoto); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	var activity model.MediaActivity
	var plan *Cleanup
	var total model.CleanupPlan
	req := cleanupRequest(nil)
	req.Accounts = map[string]map[int64]bool{c.account: nil}
	err = OfflineCleanup(c.path, c.mediaDir, c.account, p, false, func(c *Cache) error {
		var err error
		plan, err = c.PlanCleanup(t.Context(), req, &activity, &total)
		return err
	})
	if err != nil || total.Protected.Count == 0 || total.Ordinary.Count == 0 {
		t.Fatal(total, err)
	}
	var result model.CleanupResult
	err = OfflineCleanup(c.path, c.mediaDir, c.account, p, true, func(c *Cache) error {
		return c.RunCleanup(t.Context(), plan, &activity, false, fileSize, nil, &result)
	})
	if err != nil || result.Partial || result.Removed != total.Ordinary {
		t.Fatal(result, err)
	}
	var snap model.AccountStorage
	snap.ID = c.account
	if err := OfflineStorage(t.Context(), c.path, p, &snap); err != nil || snap.Bytes != total.Protected.Bytes {
		t.Fatal(snap.Bytes, err)
	}
}

func TestCleanupRejectsLinkedSegmentDirectory(t *testing.T) {
	c := keepCache(t)
	waitRefs(t, c)
	ctx := t.Context()
	const key = "photo/41/"
	if err := c.SaveMediaKind(ctx, key, randomMedia(2*MediaChunk, 1), model.MediaPhoto); err != nil {
		t.Fatal(err)
	}
	var activity model.MediaActivity
	plan, err := c.PlanCleanup(ctx, cleanupRequest(nil), &activity, new(model.CleanupPlan))
	if err != nil {
		t.Fatal(err)
	}
	f, err := c.files()
	if err != nil {
		t.Fatal(err)
	}
	path := f.pathOf(f.nameOf(key), 0)
	dir := filepath.Dir(path)
	outside := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Rename(dir, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir); err != nil {
		t.Skip(err)
	}
	var result model.CleanupResult
	if err := c.RunCleanup(ctx, plan, &activity, false, fileSize, nil, &result); err == nil || result.Removed.Count != 0 {
		t.Fatal(result, err)
	}
	if _, err := os.Stat(filepath.Join(outside, filepath.Base(path))); err != nil {
		t.Fatal(err)
	}
}
