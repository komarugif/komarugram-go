// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

const (
	testGroup   = -1000000000005
	testChannel = -1000000000007
	testUnknown = -1000000000009
)

// retentionCache has a photo of three days ago, small and large, in a chat of
// each type, and what no age may take.
func retentionCache(t *testing.T, path string) *Cache {
	t.Helper()
	ctx := context.Background()
	c, err := Open(path, "a", nil)
	if err != nil {
		t.Fatal(err)
	}
	c.SetKeep(true, true)
	waitRefs(t, c)
	type rights struct{ Broadcast bool }
	type peer struct {
		Name, Kind string
		Rights     rights
	}
	if err := c.Put(ctx, "peers", map[int64]peer{testGroup: {Name: "Group", Kind: "channel"}, testChannel: {Name: "Channel", Kind: "channel", Rights: rights{true}}}); err != nil {
		t.Fatal(err)
	}
	story := withMedia(testChannel, 9, "story", "photo/90")
	story.StoryOf = &model.StoryRef{}
	if err := c.SaveMessages(ctx, []model.Message{
		withMedia(1, 1, "private", "photo/10"), withMedia(testGroup, 2, "group", "photo/20"), withMedia(testChannel, 3, "channel", "photo/30"),
		withMedia(testGroup, 4, "shared", "photo/40"), withMedia(testChannel, 5, "shared", "photo/40"),
		withMedia(testChannel, 6, "deleted", "photo/60"), withMedia(testUnknown, 7, "unknown", "photo/70"),
		withMedia(2, 8, "another chat", "photo/80"), story,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MarkDeleted(ctx, testChannel, []int{6}, nil); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{10, 20, 30, 40, 60, 70, 80, 90} {
		savePhoto(t, c, id)
	}
	if err := c.SaveMedia(ctx, "avatar/1/2", []byte("avatar")); err != nil {
		t.Fatal(err)
	}
	unused(t, c, 3)
	return c
}

func savePhoto(t *testing.T, c *Cache, id int) {
	t.Helper()
	for key, size := range map[string]int{"/": 2 * MediaChunk, "/s": 1000} {
		if err := c.SaveMedia(context.Background(), fmt.Sprintf("photo/%d%s", id, key), randomMedia(size, int64(id))); err != nil {
			t.Fatal(err)
		}
	}
}

// unused makes every medium one used last days ago.
func unused(t *testing.T, c *Cache, days int) {
	t.Helper()
	used := time.Now().Add(-time.Duration(days)*24*time.Hour - time.Minute).UnixNano()
	c.mu.Lock()
	_, err := c.db.Exec(`UPDATE media SET used=?`, used)
	c.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	f, err := c.files()
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	for _, e := range f.entries {
		e.used, e.dirty = used, true
	}
	f.mu.Unlock()
	if err := f.flush(true); err != nil {
		t.Fatal(err)
	}
}

// photosLeft are the photos the cache has, without using them: whole, or it
// fails.
func photosLeft(t *testing.T, c *Cache) []string {
	t.Helper()
	items := map[string]*storedObject{}
	if err := scanObjects(context.Background(), c.db, c.mediaFiles, items); err != nil {
		t.Fatal(err)
	}
	var out []string
	for id, o := range items {
		if id == "avatar/1/2" {
			out = append(out, "avatar")
		} else if o.size != 2*MediaChunk+1000 {
			t.Fatalf("%s is left in part: %d bytes", id, o.size)
		} else {
			out = append(out, id[len("photo/"):])
		}
	}
	slices.Sort(out)
	return out
}

func keepFor(k model.KeepMedia) *model.KeepMedia { return &k }

func TestSweepAges(t *testing.T) {
	ctx := context.Background()
	all := []string{"10", "20", "30", "40", "60", "70", "80", "90", "avatar"}
	without := func(ids ...string) []string {
		return slices.DeleteFunc(slices.Clone(all), func(id string) bool { return slices.Contains(ids, id) })
	}
	day, week := model.KeepDay, model.KeepWeek
	for name, test := range map[string]struct {
		keep  [model.StorageRules]model.KeepMedia
		setup func(t *testing.T, c *Cache)
		want  []string
	}{
		"never":           {want: all},
		"not yet":         {keep: [4]model.KeepMedia{week, week, week, week}, want: all},
		"private":         {keep: [4]model.KeepMedia{day}, want: without("10", "80")},
		"groups":          {keep: [4]model.KeepMedia{model.RuleGroups: day}, want: without("20")},
		"channels":        {keep: [4]model.KeepMedia{model.RuleChannels: day}, want: without("30")},
		"stories":         {keep: [4]model.KeepMedia{model.RuleStories: day}, want: without("90")},
		"longest of two":  {keep: [4]model.KeepMedia{model.RuleGroups: day, model.RuleChannels: week}, want: without("20")},
		"both types":      {keep: [4]model.KeepMedia{model.RuleGroups: day, model.RuleChannels: day}, want: without("20", "30", "40", "70")},
		"everything":      {keep: [4]model.KeepMedia{day, day, day, day}, want: []string{"60", "avatar"}},
		"exception stays": {keep: [4]model.KeepMedia{day}, setup: except(1, model.KeepForever), want: without("80")},
		"exception goes":  {setup: except(1, day), want: without("10")},
		"exception of a shared chat": {keep: [4]model.KeepMedia{model.RuleGroups: day, model.RuleChannels: day},
			setup: except(testChannel, model.KeepForever), want: without("20", "70")},
		"used again": {keep: [4]model.KeepMedia{day}, setup: func(t *testing.T, c *Cache) {
			// The small rendition alone keeps the large one.
			if b, err := c.Media(ctx, "photo/10/s"); err != nil || len(b) == 0 {
				t.Fatal(err)
			}
		}, want: without("80")},
		"in use": {keep: [4]model.KeepMedia{day}, setup: func(t *testing.T, c *Cache) {
			file, err := c.MediaFile(ctx, "photo/10/", 2*MediaChunk)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { file.Close() })
		}, want: without("80")},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "h")
			c := retentionCache(t, path)
			defer func() { c.Close() }()
			if test.setup != nil {
				test.setup(t, c)
			}
			gone, err := c.Sweep(ctx, model.StoragePolicy{Keep: test.keep}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if got := photosLeft(t, c); !slices.Equal(got, test.want) {
				t.Fatalf("left %v, want %v", got, test.want)
			}
			if n := len(all) - len(test.want); gone.Count != int64(n) || gone.Bytes != int64(n)*(2*MediaChunk+1000) {
				t.Fatalf("told of %+v, %d went", gone, n)
			}
			if name == "in use" {
				return
			}
			// As the next start finds it.
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
			if c, err = Open(path, "a", nil); err != nil {
				t.Fatal(err)
			}
			waitRefs(t, c)
			if _, err := c.Sweep(ctx, model.StoragePolicy{Keep: test.keep}, time.Now()); err != nil {
				t.Fatal(err)
			}
			if got := photosLeft(t, c); !slices.Equal(got, test.want) {
				t.Fatalf("left %v after a restart, want %v", got, test.want)
			}
		})
	}
}

func except(chat int64, keep model.KeepMedia) func(*testing.T, *Cache) {
	return func(t *testing.T, c *Cache) {
		if err := c.SetException(context.Background(), chat, &keep); err != nil {
			t.Fatal(err)
		}
	}
}

// A maximum lower than what there is takes the media used longest ago, small
// and large, and leaves the protected and a chat kept for ever; writes keep to
// it after.
func TestSweepLimit(t *testing.T) {
	ctx := context.Background()
	c := retentionCache(t, filepath.Join(t.TempDir(), "h"))
	defer c.Close()
	except(2, model.KeepForever)(t, c)
	if _, err := c.Sweep(ctx, model.StoragePolicy{Limit: model.NoMediaLimit}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := photosLeft(t, c); len(got) != 9 {
		t.Fatalf("no maximum left %v", got)
	}
	// Used now, it outlives the others.
	if _, err := c.Media(ctx, "photo/20/"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Media(ctx, "photo/20/s"); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.mediaBudget = 4000
	c.mu.Unlock()
	limit := int64(7*MediaChunk + 4000)
	if _, err := c.Sweep(ctx, model.StoragePolicy{Limit: limit}, time.Now()); err != nil {
		t.Fatal(err)
	}
	files := func() (out []string) {
		c.mediaFiles.mu.Lock()
		defer c.mediaFiles.mu.Unlock()
		for id := range c.mediaFiles.entries {
			out = append(out, id)
		}
		slices.Sort(out)
		return out
	}
	if got := files(); !slices.Equal(got, []string{"photo/20/", "photo/60/", "photo/80/"}) {
		t.Fatalf("files left %v", got)
	}
	for _, key := range []string{"photo/20/s", "photo/60/s", "photo/80/s"} {
		if b, err := c.Media(ctx, key); err != nil || len(b) == 0 {
			t.Fatalf("%s went: %v", key, err)
		}
	}
	// A message of the chat kept for ever that comes later is kept too.
	if err := c.SaveMessages(ctx, []model.Message{withMedia(2, 100, "later", "photo/100"), withMedia(1, 101, "later", "photo/101")}); err != nil {
		t.Fatal(err)
	}
	savePhoto(t, c, 100)
	savePhoto(t, c, 101)
	for i := range 4 {
		savePhoto(t, c, 200+i)
	}
	got := files()
	for _, id := range []string{"photo/60/", "photo/80/", "photo/100/", "photo/203/"} {
		if !slices.Contains(got, id) {
			t.Fatalf("%s is not among %v", id, got)
		}
	}
	if slices.Contains(got, "photo/101/") {
		t.Fatal("an ordinary medium outlived the maximum")
	}
	// Without the exception it goes as the others do.
	if err := c.SetException(ctx, 2, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Sweep(ctx, model.StoragePolicy{Limit: 3*MediaChunk + 4000}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := files(); slices.Contains(got, "photo/80/") || !slices.Contains(got, "photo/60/") {
		t.Fatalf("left %v", got)
	}
}

// Storage tells the exceptions and what nothing removes on its own.
func TestStorageExceptions(t *testing.T) {
	c := retentionCache(t, filepath.Join(t.TempDir(), "h"))
	defer c.Close()
	except(testGroup, model.KeepForever)(t, c)
	except(testChannel, model.KeepDay)(t, c)
	a := model.AccountStorage{ID: "a"}
	if err := c.Storage(context.Background(), &a); err != nil {
		t.Fatal(err)
	}
	want := []model.StorageException{{Chat: testChannel, Title: "Channel", Rule: model.RuleChannels, Keep: model.KeepDay}, {Chat: testGroup, Title: "Group", Rule: model.RuleGroups}}
	if !slices.Equal(a.Exceptions, want) {
		t.Fatalf("%+v", a.Exceptions)
	}
	// The group's own photo, the one it shares, and the protected.
	if one := int64(2*MediaChunk + 1000); a.Held != 3*one {
		t.Fatalf("%d held, want %d", a.Held, 3*one)
	}
}
