// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"database/sql"
	"io"
	"net/url"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/securedb"

	_ "github.com/ncruces/go-sqlite3/driver"
)

// brokenCache is a store whose cache has the tables of sql, as a build of
// before or after could have left them, and a connection to Telegram, which
// serves files and the chat's messages.
func brokenCache(t *testing.T, chat int64, ids []int, schema string) (*Store, *autoNetwork) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "h")
	s := New(nil)
	if err := s.Configure(ctx, "a", path, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	n := &autoNetwork{asked: map[int64]int{}}
	s.history.pool = testMediaPool{tg.NewClient(telegram.InvokeFunc(n.invoke))}
	s.history.api = tg.NewClient(telegram.InvokeFunc(serveIDs(ids)))
	s.history.peers[chat] = peerRecord{ID: chat, Hash: 1, Kind: "user"}
	s.history.top[chat] = ids[len(ids)-1]
	// The connection reads the database as it opens, to register the search
	// (historycache's extension): it is to wait for the cache's backfill from
	// then on, not from its first statement.
	uri, err := securedb.FileURI(path+".plain", url.Values{"_pragma": {"busy_timeout(5000)"}})
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", uri)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Take the write lock before reading or changing the schema. Otherwise
	// a backfill can hold the write lock while the DDL holds a read lock,
	// and SQLite returns SQLITE_BUSY immediately to break the deadlock.
	if _, err := db.Exec(`BEGIN EXCLUSIVE; ` + schema + `; COMMIT;`); err != nil {
		t.Fatal(err)
	}
	return s, n
}

// A history is read from Telegram, page after page, with a cache that fails
// to read and to keep messages.
func TestHistoryWithoutTheCache(t *testing.T) {
	const chat = int64(5)
	ids := idsFrom(1, 300, 1)
	s, _ := brokenCache(t, chat, ids, `DROP TABLE messages; CREATE TABLE messages(chat INTEGER)`)
	s.OpenChat(chat)
	h := waitHistory(t, s, chat)
	if h.Err != nil || len(h.Messages) == 0 {
		t.Fatalf("the newest page: %d messages, %v", len(h.Messages), h.Err)
	}
	h = pageOlder(t, s, chat)
	if got := historyIDs(h); h.Err != nil || !slices.Equal(got, ids) {
		t.Fatalf("%d messages, %v", len(got), h.Err)
	}
	if err := s.Handle(context.Background(), newMessage(chat, 301)); err != nil {
		t.Fatal("a new message:", err)
	}
	if got := historyIDs(s.History(chat)); got[len(got)-1] != 301 {
		t.Fatal("the new message is not shown")
	}
}

// Media download and show with a cache that fails to read and to keep them,
// as one a build of before or after changed: a picture whole, a video by its
// parts.
func TestMediaWithoutTheCache(t *testing.T) {
	ctx := context.Background()
	s, n := brokenCache(t, autoUser, []int{1}, `DROP TABLE media; CREATE TABLE media(key TEXT PRIMARY KEY); DROP TABLE media_files; CREATE TABLE media_files(name TEXT PRIMARY KEY)`)
	picture := autoMessage(s, autoUser, 1, model.MessagePhoto, 1)
	video := autoMessage(s, autoUser, 2, model.MessageVideo, 3)
	for range 2 {
		if b, err := s.Media(ctx, picture); err != nil || int64(len(b)) != picture.Media.Size {
			t.Fatalf("the picture: %d bytes, %v", len(b), err)
		}
	}
	r, size, done, err := s.MediaStream(ctx, video)
	if err != nil {
		t.Fatal("the video does not open:", err)
	}
	defer done()
	b, err := io.ReadAll(io.NewSectionReader(r, 0, size))
	if err != nil || int64(len(b)) != video.Media.Size {
		t.Fatalf("the video: %d bytes, %v", len(b), err)
	}
	if n.count(1) != 2 || n.count(2) != 3 {
		t.Fatalf("asked %d times for the picture and %d for the parts of the video", n.count(1), n.count(2))
	}
}
