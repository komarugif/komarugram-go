// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"komarugram/internal/diskspace"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/security"
)

// A database without room for a write gives it the room of the ordinary
// media used longest ago, and never that of the protected ones; without any
// it says so, and is as it was.
func TestFullDatabaseMakesRoom(t *testing.T) {
	c := keepCache(t)
	ctx := t.Context()
	told := make(chan bool, 4)
	c.OnFull(func(full bool) { told <- full })
	if err := c.SaveMessages(ctx, []model.Message{withMedia(1, 5, "kept", "photo/50"), withMedia(1, 6, "ordinary", "photo/60")}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MarkDeleted(ctx, 1, []int{5}, nil); err != nil {
		t.Fatal(err)
	}
	waitRefs(t, c)
	small := randomMedia(60<<10, 1)
	for i, key := range []string{"photo/50/s", "photo/60/s", "photo/61/s", "photo/62/s", "photo/63/s", "photo/64/s"} {
		if err := c.SaveMedia(ctx, key, small); err != nil {
			t.Fatal(i, err)
		}
	}
	if err := c.SaveMedia(ctx, "photo/50/", randomMedia(2*MediaChunk, 2)); err != nil {
		t.Fatal(err)
	}
	// SQLite tells that a database cannot grow as it does of a full disk.
	limit := func(more int) {
		t.Helper()
		c.mu.Lock()
		defer c.mu.Unlock()
		if _, err := c.db.Exec(fmt.Sprintf(`PRAGMA max_page_count=%d`, int(c.pageCount())+more)); err != nil {
			t.Fatal(err)
		}
	}
	limit(0)
	long := msg(1, 7, strings.Repeat("long ", 40<<10))
	if err := c.SaveMessages(ctx, []model.Message{long}); err != nil {
		t.Fatal("the media used longest ago did not make room:", err)
	}
	if b, err := c.Media(ctx, "photo/60/s"); err != nil || b != nil {
		t.Fatal("no media went", err)
	}
	for _, key := range []string{"photo/50/s", "photo/50/"} {
		if b, err := c.Media(ctx, key); err != nil || len(b) == 0 {
			t.Fatal("protected media went", key, err)
		}
	}
	long.Key.MessageID = 8
	long.Text = strings.Repeat("longer ", 400<<10)
	if err := c.SaveMessages(ctx, []model.Message{long}); !errors.Is(err, ErrFull) || !c.Full() {
		t.Fatal("a write without room passed", err)
	}
	if full := <-told; !full {
		t.Fatal("told of room")
	}
	if _, ok, err := c.Message(ctx, 1, 8); ok || err != nil {
		t.Fatal("half a write stayed", err)
	}
	limit(10000)
	if err := c.SaveMessages(ctx, []model.Message{long}); err != nil || c.Full() {
		t.Fatal(err)
	}
	if full := <-told; full {
		t.Fatal("not told of the room")
	}
}

// smallDisk is a directory of the test's on the volume
// KOMARUGRAM_SMALL_DISK names, which it fills: one of some 64 MB, for no
// other program to miss the room.
func smallDisk(t *testing.T) string {
	t.Helper()
	root := os.Getenv("KOMARUGRAM_SMALL_DISK")
	if root == "" {
		t.Skip("KOMARUGRAM_SMALL_DISK names no volume to fill")
	}
	if _, total, ok := diskspace.Free(root); !ok || total > 256<<20 {
		t.Fatalf("the volume of %s is of %d bytes: too large to fill", root, total)
	}
	dir, err := os.MkdirTemp(root, "full-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// fill leaves no more than left bytes free on the volume of dir, as another
// program would, and returns what gives them back.
func fill(t *testing.T, dir string, left int64) (empty func()) {
	t.Helper()
	path := filepath.Join(dir, "filler")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for size := int64(1 << 20); size >= 4096; {
		if free, _, _ := diskspace.Free(dir); free-size < left {
			size /= 2
			continue
		}
		if _, err := f.Write(make([]byte, size)); err != nil {
			size /= 2
		}
	}
	return func() { os.Remove(path) }
}

// On a volume that really fills, messages find the room of ordinary media,
// protected media stay, and what cannot be written leaves the database
// whole, which opens on a full disk too and writes again once there is room.
func TestSmallDisk(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		t.Run(fmt.Sprintf("encrypted=%v", encrypted), func(t *testing.T) { testSmallDisk(t, encrypted) })
	}
}

func testSmallDisk(t *testing.T, encrypted bool) {
	dir := smallDisk(t)
	ctx := t.Context()
	var p *security.Manager
	if encrypted {
		p = protection(t, dir, true)
	}
	c, err := Open(filepath.Join(dir, "h"), "a", p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { c.Close() }()
	c.SetKeep(true, true)
	if err := c.SaveMessages(ctx, []model.Message{withMedia(1, 5, "kept", "photo/50")}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MarkDeleted(ctx, 1, []int{5}, nil); err != nil {
		t.Fatal(err)
	}
	waitRefs(t, c)
	data := randomMedia(1<<20, 3)
	for i := range 12 {
		if err := c.SaveMedia(ctx, fmt.Sprintf("photo/%d/", 50+i), data); err != nil {
			t.Fatal(i, err)
		}
	}
	empty := fill(t, dir, 0)
	id := 100
	save := func(size int) error {
		id++
		return c.SaveMessages(ctx, []model.Message{msg(1, id, strings.Repeat("a", size))})
	}
	if err := save(2 << 20); err != nil {
		t.Fatal("messages found no room among the media:", err)
	}
	if b, err := c.Media(ctx, "photo/51/"); err != nil || b != nil {
		t.Fatal("no ordinary media went", err)
	}
	kept := func() {
		t.Helper()
		if b, err := c.Media(ctx, "photo/50/"); err != nil || !bytes.Equal(b, data) {
			t.Fatal("protected media went", len(b), err)
		}
	}
	kept()
	fill(t, dir, 0)
	for range 50 {
		if err = save(1 << 20); err != nil {
			break
		}
	}
	if !errors.Is(err, ErrFull) || !c.Full() {
		t.Fatal("the disk did not fill", err)
	}
	if err := c.SaveMedia(ctx, "photo/70/", data); !errors.Is(err, ErrFull) {
		t.Fatal("media kept on a full disk", err)
	}
	// As a restart, on the disk still full.
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if c, err = Open(filepath.Join(dir, "h"), "a", p); err != nil {
		t.Fatal("the cache does not open on a full disk:", err)
	}
	c.SetKeep(true, true)
	var check string
	if err := c.db.QueryRow(`PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
		t.Fatal(check, err)
	}
	if _, ok, err := c.Message(ctx, 1, 101); !ok || err != nil {
		t.Fatal("a message kept is gone", err)
	}
	waitRefs(t, c)
	kept()
	empty()
	if err := save(1 << 20); err != nil {
		t.Fatal("no writes though there is room:", err)
	}
	kept()
}

// Clearing the cache works on the disk it is cleared for: a full one, where
// the index has no room to be written.
func TestSmallDiskClears(t *testing.T) {
	dir := smallDisk(t)
	c, err := Open(filepath.Join(dir, "h"), "a", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	waitRefs(t, c)
	for i := range 40 {
		if err := c.SaveMediaKind(t.Context(), fmt.Sprintf("photo/%d/", i), randomMedia(100<<10, int64(i)), model.MediaPhoto); err != nil {
			t.Fatal(err)
		}
	}
	fill(t, dir, 0)
	before, _, _ := diskspace.Free(dir)
	var activity model.MediaActivity
	plan, err := c.PlanCleanup(t.Context(), cleanupRequest(nil), &activity, new(model.CleanupPlan))
	if err != nil {
		t.Fatal(err)
	}
	var result model.CleanupResult
	if err := c.RunCleanup(t.Context(), plan, &activity, false, diskspace.Allocated, nil, &result); err != nil || result.Removed.Count != 40 {
		t.Fatalf("%+v %v", result, err)
	}
	if after, _, _ := diskspace.Free(dir); after-before < 40*100<<10 {
		t.Fatal("the disk has no more room:", before, after)
	}
	left := model.AccountStorage{ID: "a"}
	if err := c.Storage(t.Context(), &left); err != nil || left.Bytes != 0 {
		t.Fatal("still counted", left.Bytes, err)
	}
}

// The protection is switched on a disk without room for a second copy of
// the media: the ordinary ones, which go with the switch, go before it.
func TestSmallDiskSwitchesProtection(t *testing.T) {
	dir := smallDisk(t)
	p, err := security.OpenPath(filepath.Join(dir, "security"), new(fakeTPM))
	if err != nil {
		t.Fatal(err)
	}
	c := openProtected(t, dir, p)
	data := seedKeptFiles(t, c)
	media := randomMedia(1<<20, 9)
	for i := range 8 {
		if err := c.SaveMedia(t.Context(), fmt.Sprintf("photo/%d/x", 200+i), media); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	p.SetMigration(func() error { return ProtectFile(c.path, "", "a", p) })
	fill(t, dir, 200<<10)
	if err := p.Enable(t.Context(), "test"); err != nil {
		t.Fatal("locked out for want of room:", err)
	}
	c = openProtected(t, dir, p)
	defer c.Close()
	checkKeptFiles(t, c, data, true)
}

// The room a switch needs is that of the database, told before it begins.
func TestSwitchRoom(t *testing.T) {
	c := keepCache(t)
	if err := c.SaveMessages(context.Background(), []model.Message{msg(1, 1, strings.Repeat("a", 1<<20))}); err != nil {
		t.Fatal(err)
	}
	need, free, ok := SwitchRoom(c.path, true)
	if !ok || need < 1<<20+roomStep || free <= 0 {
		t.Fatal(need, free, ok)
	}
	if _, _, ok := SwitchRoom(c.path, false); ok {
		t.Fatal("room for a database that is not there")
	}
}
