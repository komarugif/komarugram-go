// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"komarugram/internal/messenger/model"
	"maps"
	"path/filepath"
	"testing"
)

func TestStorageAccounting(t *testing.T) {
	c := keepCache(t)
	waitRefs(t, c)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(c.SaveMessages(ctx, []model.Message{withMedia(1, 1, "photo", "photo/7"), withMedia(1, 2, "same", "photo/7")}))
	_, err := c.MarkDeleted(ctx, 1, []int{1}, nil)
	must(err)
	must(c.SaveMedia(ctx, "photo/7/s", []byte("ab")))
	must(c.SaveMedia(ctx, "photo/7/", []byte("cde")))
	hit := withMedia(2, 3, "lookup", "photo/7")
	c.NoteMedia(ctx, &hit)
	must(c.SaveMedia(ctx, "legacy", []byte("a")))
	f, err := c.MediaFileKind(ctx, "document/6", MediaChunk+3, model.MediaStory)
	must(err)
	must(f.WriteChunk(1, []byte("abc")))
	must(f.Close())
	check := func(s model.AccountStorage) {
		if s.SelectedBytes(map[int64]bool{1: true, 2: true}) != 5 || s.Bytes != 9 || s.Protected != 5 || s.Shared != 5 || s.Categories[model.StorageMisc].Bytes != 1 || s.Categories[model.StorageStories].Bytes != 3 || s.Categories[model.StoragePhotos].Count != 1 || len(s.Chats) != 2 || s.Chats[0].Bytes != 5 || s.Chats[1].Bytes != 5 || s.Messages == 0 || s.Database == 0 {
			t.Fatalf("%+v", s)
		}
	}
	var s model.AccountStorage
	must(c.Storage(ctx, &s))
	check(s)
	var disk model.AccountStorage
	must(OfflineStorage(ctx, c.path, nil, &disk))
	check(disk)
	var n int
	must(c.db.QueryRow("SELECT count(*) FROM messages WHERE chat=2").Scan(&n))
	if n != 0 {
		t.Fatal("lookup in history")
	}
	_, err = c.db.Exec("DELETE FROM media")
	must(err)
	must(c.db.QueryRow("SELECT count(*) FROM media_refs WHERE chat=2").Scan(&n))
	if n != 0 {
		t.Fatal("dangling lookup")
	}
}

func BenchmarkStorage(b *testing.B) {
	c, err := Open(filepath.Join(b.TempDir(), "history"), "test", nil)
	if err != nil {
		b.Fatal(err)
	}
	defer c.Close()
	_, err = c.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<100000)
 INSERT INTO media(key,object,data,kind) SELECT 'photo/'||i,'photo/'||i,zeroblob(16),1 FROM n;
 INSERT INTO media_refs(object,chat,message,source,kind) SELECT object,(rowid-1)%10000+1,rowid,0,1 FROM media`)
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		var a model.AccountStorage
		if err = c.Storage(context.Background(), &a); err != nil || len(a.Chats) != 10000 || a.Bytes != 1600000 {
			b.Fatal(err, len(a.Chats), a.Bytes)
		}
	}
}

// BenchmarkStorageShared is BenchmarkStorage with media shared between
// chats, as forwards make them: each of the 100,000 objects in four chats,
// and one, as a popular sticker, in all 10,000. The snapshot keeps the chats
// of every shared object for the union of a selection.
func BenchmarkStorageShared(b *testing.B) {
	c, err := Open(filepath.Join(b.TempDir(), "history"), "test", nil)
	if err != nil {
		b.Fatal(err)
	}
	defer c.Close()
	for _, q := range []string{
		`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<100000)
 INSERT INTO media(key,object,data,kind) SELECT 'photo/'||i,'photo/'||i,zeroblob(16),1 FROM n`,
		`WITH RECURSIVE k(j) AS (VALUES(0) UNION ALL SELECT j+1 FROM k WHERE j<3)
 INSERT INTO media_refs(object,chat,message,source,kind) SELECT object,(rowid*7+j*2503)%10000+1,rowid*4+j,0,1 FROM media,k`,
		`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<10000)
 INSERT OR IGNORE INTO media_refs(object,chat,message,source,kind) SELECT 'photo/1',i,1000000+i,0,1 FROM n`,
	} {
		if _, err = c.db.Exec(q); err != nil {
			b.Fatal(err)
		}
	}
	for b.Loop() {
		var a model.AccountStorage
		if err = c.Storage(context.Background(), &a); err != nil || len(a.Chats) != 10000 || a.Bytes != 1600000 || a.Shared != 1600000 {
			b.Fatal(err, len(a.Chats), a.Bytes, a.Shared)
		}
	}
}

// A saved checkpoint, as after a process exit, resumes without reading
// earlier messages again or opening a second Telegram session.
func TestStorageRestart(t *testing.T) {
	for _, secure := range []bool{false, true} {
		dir := t.TempDir()
		p := protection(t, dir, secure)
		c := openProtected(t, dir, p)
		waitRefs(t, c)
		ctx := t.Context()
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		must(c.SaveMessages(ctx, []model.Message{withMedia(1, 1, "first", "photo/1"), withMedia(2, 2, "second", "photo/2")}))
		must(c.SaveMedia(ctx, "photo/1/s", []byte("a")))
		must(c.SaveMedia(ctx, "photo/2/s", []byte("bc")))
		must(c.NoteLookups(ctx, []model.Message{withMedia(3, 3, "shared", "photo/2"), withMedia(4, 4, "uncached", "photo/4")}))
		_, err := c.db.Exec("DELETE FROM media_refs WHERE chat=2")
		must(err)
		must(c.putLocked(refsProgress, []byte("messages:1")))
		must(c.Close())
		c = openProtected(t, dir, p)
		waitRefs(t, c)
		must(c.Close())
		for range 2 {
			a := model.AccountStorage{ID: "a"}
			must(OfflineStorage(ctx, c.path, p, &a))
			if a.Bytes != 3 || a.Categories[model.StoragePhotos].Bytes != 3 || a.Shared != 2 || len(a.Chats) != 3 {
				t.Fatal(a)
			}
		}
	}
}

// The bots of an account's Mini App profiles are named from its cache,
// though no chat with them holds media.
func TestStorageNamesBots(t *testing.T) {
	c := openProtected(t, t.TempDir(), nil)
	defer c.Close()
	ctx := context.Background()
	if err := c.Put(ctx, "peers", map[int64]struct{ Name string }{777: {Name: "Shop bot"}}); err != nil {
		t.Fatal(err)
	}
	a := model.AccountStorage{Names: map[int64]string{777: "", 778: ""}}
	if err := c.Storage(ctx, &a); err != nil {
		t.Fatal(err)
	}
	if a.Names[777] != "Shop bot" || a.Names[778] != "" {
		t.Fatalf("names %v", a.Names)
	}
}

// What an object is, is told by its message, and not by its poster, which is
// asked for as a photo: a video counted among the photos with all it takes.
func TestStorageKinds(t *testing.T) {
	c := keepCache(t)
	waitRefs(t, c)
	ctx := t.Context()
	video := func(chat int64, id int, object string, kind model.MessageKind) model.Message {
		m := msg(chat, id, "")
		m.Kind, m.Media = kind, &model.MessageMedia{ID: object, Size: MediaChunk, Thumbnail: &model.MessageMedia{ID: object + "/thumb"}}
		return m
	}
	// The poster first, as the history draws it, then the file.
	draw := func(m model.Message) {
		t.Helper()
		poster := m
		poster.Kind, poster.Media = model.MessagePhoto, m.Media.Thumbnail
		for _, part := range []struct {
			m    model.Message
			size int
		}{{poster, 100}, {m, MediaChunk}} {
			if err := c.SaveMediaKind(ctx, part.m.Media.ID, make([]byte, part.size), part.m.CachedKind(part.m.Media.ID)); err != nil {
				t.Fatal(err)
			}
			c.NoteMedia(ctx, &part.m)
		}
	}
	history, round := video(1, 1, "document/1", model.MessageVideo), video(1, 2, "document/2", model.MessageRound)
	if err := c.SaveMessages(ctx, []model.Message{history, round}); err != nil {
		t.Fatal(err)
	}
	draw(history)
	// The viewer plays a video message as a video.
	played := round
	played.Kind = model.MessageVideo
	draw(played)
	// One found by the search, which the history lacks.
	draw(video(5, 9, "document/3", model.MessageVideo))
	link := msg(1, 4, "")
	link.WebPage = &model.WebPreview{Photo: &model.MessageMedia{ID: "photo/4/"}}
	if err := c.SaveMessages(ctx, []model.Message{link}); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveMediaKind(ctx, "photo/4/", make([]byte, 100), model.MediaWebPreview); err != nil {
		t.Fatal(err)
	}
	// As versions before kept them: the poster as a photo, and a sticker of
	// a pack without a kind, until it is drawn again.
	if _, err := c.db.Exec(`UPDATE media SET kind=1 WHERE key='document/1/thumb'; UPDATE media_refs SET kind=1 WHERE object='document/3'`); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveMedia(ctx, "document/5", make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	count := func() map[model.StorageCategory]int64 {
		t.Helper()
		a := model.AccountStorage{ID: "a"}
		if err := c.Storage(ctx, &a); err != nil {
			t.Fatal(err)
		}
		out := map[model.StorageCategory]int64{}
		for k, amount := range a.Categories {
			if amount.Count > 0 {
				out[model.StorageCategory(k)] = amount.Count
			}
		}
		return out
	}
	if got, want := count(), (map[model.StorageCategory]int64{model.StorageVideos: 2, model.StorageVoice: 1, model.StoragePhotos: 1, model.StorageMisc: 1}); !maps.Equal(got, want) {
		t.Fatalf("by category %v, want %v", got, want)
	}
	c.NoteMedia(ctx, &model.Message{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "document/5"}})
	if got := count(); got[model.StorageStickers] != 1 || got[model.StorageMisc] != 0 {
		t.Fatalf("the sticker drawn again is %v", got)
	}
}
