// Package historycache stores account history, media and disposable measurements.
package historycache

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/securedb"
	"komarugram/internal/messenger/security"

	_ "github.com/ncruces/go-sqlite3/driver"
)

type Cache struct {
	mu sync.Mutex
	// keepDeleted keeps messages Telegram deleted, marked so;
	// keepEdits keeps what others' messages were before an edit. They
	// are not under mu: the window sets them, and must not wait for
	// whoever holds the cache.
	keepDeleted, keepEdits atomic.Bool
	db                     *sql.DB
	account, path          string
	protection             *security.Manager
	encrypted              bool
	closed                 bool
	// mediaBudget bounds the media table; mediaBytes is its size, -1 until
	// counted.
	mediaBudget, mediaBytes int64
	// mediaLimit is the maximum of all the media, the files with the table
	// (SetMediaLimit); smallBytes is mediaBytes as last counted, for the
	// files, which are not under mu.
	mediaLimit, smallBytes atomic.Int64
	// mediaSlack is what stayed over mediaBudget at the last eviction, of
	// media it could not evict (refs.go): the next eviction waits for an
	// eighth of the budget more.
	mediaSlack int64
	// refs is the protection of the media (refs.go); filesSlackReset
	// tells the media files to try evicting again once it is known.
	refs            refs
	filesSlackReset atomic.Bool
	unregister      func()
	unregisterPlain func()
	// envIDs are the ids of environments in row_envs; heightsChecked, when
	// the heights of each chat, and heightsCheckedAll of all chats, were
	// last held to heightLimits (heights.go). mu guards them.
	envIDs            map[model.RenderEnvironment]int64
	heightLimits      heightLimits
	heightsChecked    map[int64]time.Time
	heightsCheckedAll time.Time
	// mediaGate orders download commits and migration writes against cleanup.
	// A move that read the table before the epoch changed retries its read.
	mediaGate sync.RWMutex
	epoch     atomic.Uint64
	cleaning  atomic.Bool
	// filesMu guards the media files, opened at their first use, and the
	// directory they are in; it is taken before mu.
	filesMu    sync.Mutex
	mediaDir   string
	mediaFiles *mediaFiles
	// moving moves the large media of the table to files, until stop.
	// downloadKeyMu makes the key of downloads once.
	downloadKeyMu sync.Mutex
	moving        sync.WaitGroup
	movingStarted bool
	// cuts are the times messages of each chat were cleared
	// (messages_clear.go); mu guards them.
	cuts map[int64]cuts
	// compaction is where the compaction of the database stands (compact.go).
	compaction compaction
	// disk is what the cache knows of the room on its volume (full.go).
	disk fullDisk
	stop chan struct{}
	// batch is how many messages are saved in one transaction, 0 for all.
	batch int
	// readOnly is set for a cache another process writes (follow.go).
	readOnly bool
}

func Open(path, account string, protection *security.Manager) (*Cache, error) {
	return OpenWithMediaDir(path, "", account, protection)
}

// OpenWithMediaDir knows the media directory before opening SQLite, so
// recovery cannot mistake a separate cache volume for path+".media".
func OpenWithMediaDir(path, dir, account string, protection *security.Manager) (*Cache, error) {
	if protection != nil && protection.Enabled() && !protection.Disabling() {
		if err := ProtectFile(path, dir, account, protection); err != nil {
			return nil, err
		}
	}
	c := &Cache{path: path, mediaDir: dir, account: account, protection: protection, mediaBudget: mediaBudget, stop: make(chan struct{}), envIDs: map[model.RenderEnvironment]int64{}, heightLimits: defaultHeightLimits, heightsChecked: map[int64]time.Time{}}
	if runtime.GOOS == "js" {
		c.batch = webBatch
	}
	c.SetMediaLimit(0)
	if err := c.open(); err != nil {
		return nil, err
	}
	if protection != nil {
		c.unregister = protection.AddMigration(c.Protect)
		c.unregisterPlain = protection.AddUnmigration(c.Unprotect)
	}
	go c.indexExisting()
	go c.backfillRefs()
	return c, nil
}
func (c *Cache) open() error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0700); err != nil {
		return err
	}
	var err error
	c.encrypted = c.protection != nil && c.protection.Enabled()
	if c.encrypted && c.protection.Disabling() {
		if _, e := os.Stat(c.path + ".plain"); e == nil {
			c.encrypted = false
		}
	}
	if c.encrypted {
		c.db, err = securedb.Open(c.protection, c.path+".secure", c.account)
	} else {
		// Create with restrictive permissions before SQLite opens it.
		f, e := os.OpenFile(c.path+".plain", os.O_CREATE|os.O_RDWR, 0600)
		if e != nil {
			return e
		}
		f.Close()
		c.db, err = sql.Open("sqlite3", c.path+".plain")
	}
	if err != nil {
		return err
	}
	c.db.SetMaxOpenConns(1)
	c.mediaBytes = -1
	// Telegram's language packs were kept here, a copy an account, under
	// "language/"; package langpack keeps one for all now.
	_, err = c.db.Exec(`PRAGMA temp_store=memory;
 CREATE TABLE IF NOT EXISTS messages(chat INTEGER, id INTEGER, payload BLOB, deleted INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(chat,id));
 CREATE TABLE IF NOT EXISTS global_deletions(id INTEGER PRIMARY KEY);
 CREATE TABLE IF NOT EXISTS kv(key TEXT PRIMARY KEY, value BLOB);
 CREATE TABLE IF NOT EXISTS scheduled_messages(chat INTEGER NOT NULL,id INTEGER NOT NULL,payload BLOB NOT NULL,PRIMARY KEY(chat,id));
 CREATE TABLE IF NOT EXISTS outbox(id INTEGER UNIQUE NOT NULL,payload BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS outbox_files(id INTEGER NOT NULL,file INTEGER NOT NULL,part INTEGER NOT NULL,data BLOB NOT NULL,PRIMARY KEY(id,file,part));
 CREATE TABLE IF NOT EXISTS local_media(key TEXT PRIMARY KEY,data BLOB NOT NULL);
 ` + heightsSchema + `
 CREATE TABLE IF NOT EXISTS media(key TEXT PRIMARY KEY,data BLOB,used INTEGER);
 CREATE TABLE IF NOT EXISTS media_files(name TEXT PRIMARY KEY,id TEXT,size INTEGER,chunks BLOB,used INTEGER);
 CREATE TABLE IF NOT EXISTS downloads(id INTEGER PRIMARY KEY,chat INTEGER,message INTEGER,media TEXT,name TEXT,path TEXT,size INTEGER,modified INTEGER,added INTEGER,tags BLOB,topic INTEGER NOT NULL DEFAULT 0,kind INTEGER NOT NULL DEFAULT 0,thumb BLOB);
 CREATE INDEX IF NOT EXISTS downloads_media ON downloads(media);
 CREATE TABLE IF NOT EXISTS edits(chat INTEGER,id INTEGER,at INTEGER,payload BLOB,PRIMARY KEY(chat,id,at));
 CREATE TABLE IF NOT EXISTS spans(chat INTEGER,low INTEGER,high INTEGER,PRIMARY KEY(chat,low));
 ` + refsSchema + exceptionsSchema + `
 CREATE TABLE IF NOT EXISTS verified(chat INTEGER,low INTEGER,high INTEGER,chain INTEGER,PRIMARY KEY(chat,low));
 DROP INDEX IF EXISTS photos;
 DELETE FROM kv WHERE key >= 'language/' AND key < 'language0';
 CREATE INDEX IF NOT EXISTS photo_videos ON messages(chat,id) WHERE ` + photoWhere + `;
 CREATE INDEX IF NOT EXISTS gifs ON messages(chat,id) WHERE ` + gifWhere + `;
 CREATE INDEX IF NOT EXISTS chat_audio ON messages(chat,id) WHERE ` + audioWhere + `;
 CREATE INDEX IF NOT EXISTS chat_stories ON messages(chat,id) WHERE ` + storyWhere + `;`)
	for _, col := range [][3]string{{"edits", "replaced", "INTEGER NOT NULL DEFAULT 0"}, {"downloads", "topic", "INTEGER NOT NULL DEFAULT 0"}, {"downloads", "kind", "INTEGER NOT NULL DEFAULT 0"}, {"downloads", "thumb", "BLOB"},
		// The object a medium belongs to and its kind (refs.go); NULL until
		// the backfill gives rows of before them.
		{"media", "object", "TEXT"}, {"media", "kind", "INTEGER NOT NULL DEFAULT 0"},
		{"media_files", "object", "TEXT"}, {"media_files", "kind", "INTEGER NOT NULL DEFAULT 0"}} {
		if err == nil {
			err = c.addColumn(col[0], col[1], col[2])
		}
	}
	if err == nil {
		_, err = c.db.Exec(journalSchema + storageSchema)
	}
	if err == nil {
		err = c.loadProtectedLocked()
	}
	if err == nil {
		err = c.loadExemptLocked()
	}
	if err == nil {
		err = c.initSearch()
	}
	if err != nil {
		c.db.Close()
	}
	return err
}

// addColumn adds column, of the type and default of def, to table when it
// has none: a table made before the column was.
func (c *Cache) addColumn(table, column, def string) error {
	rows, err := c.db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	_, err = c.db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + def)
	return err
}

func removePlain(path string) error {
	for _, suffix := range []string{".plain", ".plain-journal", ".plain-wal", ".plain-shm"} {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func removeSecure(path string) error {
	for _, suffix := range []string{".secure", ".secure-journal", ".secure-wal", ".secure-shm"} {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// PurgePlain removes an old unencrypted cache; kept for explicit cleanup.
func PurgePlain(path string) error { return removePlain(path) }

func (c *Cache) Close() error {
	if c.unregister != nil {
		c.unregister()
	}
	if c.unregisterPlain != nil {
		c.unregisterPlain()
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	close(c.stop)
	c.moving.Wait()
	c.filesMu.Lock()
	if c.mediaFiles != nil {
		c.mediaFiles.close()
	}
	c.filesMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return c.db.Close()
}

func (c *Cache) put(ctx context.Context, key string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.db.ExecContext(ctx, `INSERT INTO kv(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, b)
	return err
}

// protectedPrefixes names the kv keys that hold secrets bound to the
// database's own encryption: they are never written to a plaintext cache,
// and they do not survive the cache's unprotection. The wallet's TON
// Connect session keys live here (GRAM_WALLET.md §2.5): a key kept for a
// connected dApp serves its requests without the account's password, so
// it must not sit in a database everyone with the file can read.
var protectedPrefixes = []string{"wallet-ton-connect/"}

// ErrNotProtected is what a secret is answered with when the cache is not
// encrypted: the secret would sit in a file anyone with it can read.
var ErrNotProtected = errors.New("historycache: the database is not encrypted")

// Encrypted tells whether the cache is encrypted at rest. A secret is
// stored only while it is.
func (c *Cache) Encrypted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.encrypted
}

// PutProtected stores a value under a key of protectedPrefixes: a value
// the database's encryption itself protects. A plaintext cache refuses
// it, and the value does not survive Unprotect.
func (c *Cache) PutProtected(ctx context.Context, key string, value any) error {
	if !strings.HasPrefix(key, "wallet-ton-connect/") {
		return errors.New("historycache: not a protected key")
	}
	c.mu.Lock()
	encrypted := c.encrypted
	c.mu.Unlock()
	if !encrypted {
		return ErrNotProtected
	}
	return c.Put(ctx, key, value)
}

// DeleteKey drops one kv entry.
func (c *Cache) DeleteKey(ctx context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.db.ExecContext(ctx, `DELETE FROM kv WHERE key=?`, key)
	return err
}

// dropProtectedLocked removes the secrets from the database, called as the
// cache turns plaintext: they were the encryption's, and the plaintext
// copy is not to carry them.
func (c *Cache) dropProtectedLocked() error {
	for _, prefix := range protectedPrefixes {
		if _, err := c.db.Exec(`DELETE FROM kv WHERE key GLOB ?`, prefix+"*"); err != nil {
			return err
		}
	}
	return nil
}

func (c *Cache) putAll(ctx context.Context, values map[string]any) error {
	if len(values) == 0 {
		return nil
	}
	encoded := make(map[string][]byte, len(values))
	for key, value := range values {
		b, err := json.Marshal(value)
		if err != nil {
			return err
		}
		encoded[key] = b
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for key, b := range encoded {
		if _, err = tx.ExecContext(ctx, `INSERT INTO kv(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, b); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (c *Cache) Get(ctx context.Context, key string, value any) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b []byte
	err := c.db.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, key).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(b, value)
}

// webBatch is how many messages are saved at once in a browser.
const webBatch = 10

// saveMessages saves msgs, in batches where the cache has a batch. A page
// has one thread: a hundred messages saved in one go held it for most of a
// second, longer than the sound queued. Between the batches the page and
// the readers of the cache have their turn. A failure leaves the batches
// before it saved: the span of a page is added only once all of it is, and
// messages saved again stay as they are.
func (c *Cache) saveMessages(ctx context.Context, msgs []model.Message) error {
	for i := range msgs {
		if msgs[i].Key.AccountID != c.account {
			return errors.New("historycache: wrong account")
		}
	}
	for c.batch > 0 && len(msgs) > c.batch {
		if err := c.saveBatch(ctx, msgs[:c.batch]); err != nil {
			return err
		}
		msgs = msgs[c.batch:]
		// Only a timer gives the page its turn: Gosched stays in Go.
		time.Sleep(time.Millisecond)
	}
	return c.saveBatch(ctx, msgs)
}

// saveBatch saves msgs, all or none.
func (c *Cache) saveBatch(ctx context.Context, msgs []model.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	edited := false
	q := prepared(tx)
	for _, m := range msgs {
		if m.Key.ChatID > -1000000000000 {
			var deleted int
			if err = q.QueryRowContext(ctx, `SELECT count(*) FROM global_deletions WHERE id=?`, m.Key.MessageID).Scan(&deleted); err != nil {
				return err
			}
			if deleted != 0 {
				continue
			}
		}
		if c.keepEdits.Load() && !m.Outgoing {
			kept, err := keepEdit(ctx, q, m, c.keepDeleted.Load())
			if err != nil {
				return err
			}
			edited = edited || kept
		}
		b, err := json.Marshal(m)
		if err != nil {
			return err
		}
		// Tombstones prevent a late history response from resurrecting a deletion.
		res, err := q.ExecContext(ctx, `INSERT INTO messages(chat,id,payload) VALUES(?,?,?) ON CONFLICT(chat,id) DO UPDATE SET payload=excluded.payload WHERE messages.deleted=0`, m.Key.ChatID, m.Key.MessageID, b)
		if err != nil {
			return err
		}
		// A message deleted before is left as it is, and so are its
		// references.
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n > 0 {
			if err = refMessageTx(ctx, q, &m, refMessage, false); err != nil {
				return err
			}
			c.refs.hold(&m)
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if edited {
		return c.loadProtectedLocked()
	}
	return nil
}
func (c *Cache) delete(ctx context.Context, chat int64, ids []int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	tx, e := c.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, id := range ids {
		if chat == 0 { // Non-channel message IDs are account-wide; channels are a separate namespace.
			if _, e = tx.ExecContext(ctx, `INSERT OR IGNORE INTO global_deletions(id) VALUES(?)`, id); e != nil {
				return e
			}
			_, e = tx.ExecContext(ctx, `UPDATE messages SET payload=NULL,deleted=1 WHERE id=? AND chat > -1000000000000`, id)
			if e == nil {
				_, e = tx.ExecContext(ctx, `DELETE FROM media_refs WHERE message=? AND chat > -1000000000000 AND source IN (0,2)`, id)
			}
		} else {
			_, e = tx.ExecContext(ctx, `INSERT INTO messages(chat,id,deleted) VALUES(?,?,1) ON CONFLICT(chat,id) DO UPDATE SET payload=NULL,deleted=1`, chat, id)
			if e == nil {
				_, e = tx.ExecContext(ctx, `DELETE FROM media_refs WHERE chat=? AND message=? AND source IN (0,2)`, chat, id)
			}
		}
		if e != nil {
			return e
		}
	}
	return tx.Commit()
}

// Around reads a bounded window containing the logical anchor (or the latest
// page), within the anchor's span (or the newest): see Span.
func (c *Cache) Around(ctx context.Context, chat int64, anchor int, limit int) ([]model.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	low, high, ok, err := c.bounds(ctx, chat, anchor)
	if err != nil || !ok {
		return nil, err
	}
	var rows *sql.Rows
	if anchor == 0 {
		rows, err = c.db.QueryContext(ctx, `SELECT payload FROM (SELECT id,payload FROM messages WHERE chat=? AND deleted!=1 AND id>=? AND id<=? ORDER BY id DESC LIMIT ?) ORDER BY id`, chat, low, high, limit)
	} else {
		rows, err = c.db.QueryContext(ctx, `SELECT payload FROM (SELECT id,payload FROM (SELECT id,payload FROM messages WHERE chat=? AND deleted!=1 AND id<=? AND id>=? ORDER BY id DESC LIMIT ?) UNION ALL SELECT id,payload FROM (SELECT id,payload FROM messages WHERE chat=? AND deleted!=1 AND id>? AND id<=? ORDER BY id LIMIT ?)) ORDER BY id`, chat, anchor, low, limit/2, chat, anchor, high, limit/2)
	}
	if err != nil {
		return nil, err
	}
	return readMessages(rows)
}

// readMessages reads the payloads of rows, and closes them.
func readMessages(rows *sql.Rows) ([]model.Message, error) {
	defer rows.Close()
	var out []model.Message
	var err error
	for rows.Next() {
		var b []byte
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		var m model.Message
		if err = json.Unmarshal(b, &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Message returns one message of chat; ok is false when the cache does not
// have it, or has it deleted.
func (c *Cache) Message(ctx context.Context, chat int64, id int) (m model.Message, ok bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b []byte
	err = c.db.QueryRowContext(ctx, `SELECT payload FROM messages WHERE chat=? AND id=? AND deleted!=1`, chat, id).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return m, false, nil
	}
	if err != nil {
		return m, false, err
	}
	return m, true, json.Unmarshal(b, &m)
}

// senderBatch is how many rows SenderMessage reads under the lock at once.
const senderBatch = 5000

// SenderMessage is a message the cache has of sender in a group or a
// channel, the newest of the rows read first, for Telegram to give the
// sender by (inputUserFromMessage); ok is false when it has none. No index
// has the sender: the rows are read in batches, the lock let go between
// them, so that the history is not held up while they are.
func (c *Cache) SenderMessage(ctx context.Context, sender int64) (key model.MessageKey, ok bool, err error) {
	var last int64
	c.mu.Lock()
	err = c.db.QueryRowContext(ctx, `SELECT coalesce(max(rowid),0) FROM messages`).Scan(&last)
	c.mu.Unlock()
	if err != nil {
		return key, false, err
	}
	for high := last; high > 0; high -= senderBatch {
		if err := ctx.Err(); err != nil {
			return key, false, err
		}
		var chat, id int64
		c.mu.Lock()
		err = c.db.QueryRowContext(ctx, `SELECT chat, id FROM messages WHERE rowid>? AND rowid<=? AND chat<0 AND deleted!=1
			AND json_extract(CAST(payload AS TEXT),'$.SenderID')=? ORDER BY rowid DESC LIMIT 1`, high-senderBatch, high, sender).Scan(&chat, &id)
		c.mu.Unlock()
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return key, false, err
		}
		return model.MessageKey{AccountID: c.account, ChatID: chat, MessageID: model.MessageID(id)}, true, nil
	}
	return key, false, nil
}

// MessagesFrom are the ids of the messages the cache has of sender in chat,
// but for those kept deleted. No index has the sender: the chat's rows are
// read in batches, as SenderMessage reads them.
func (c *Cache) MessagesFrom(ctx context.Context, chat, sender int64) (ids []int, err error) {
	batch := func(after int) (last, n int, err error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		rows, err := c.db.QueryContext(ctx, `SELECT id, coalesce(json_extract(CAST(payload AS TEXT),'$.SenderID')=?,0)
			FROM messages WHERE chat=? AND id>? AND deleted=0 AND payload IS NOT NULL ORDER BY id LIMIT ?`, sender, chat, after, senderBatch)
		if err != nil {
			return 0, 0, err
		}
		defer rows.Close()
		for ; rows.Next(); n++ {
			var theirs bool
			if err := rows.Scan(&last, &theirs); err != nil {
				return 0, 0, err
			}
			if theirs {
				ids = append(ids, last)
			}
		}
		return last, n, rows.Err()
	}
	for after := 0; ; {
		last, n, err := batch(after)
		if err != nil {
			return nil, err
		}
		if n < senderBatch {
			return ids, nil
		}
		after = last
	}
}

// viewportKey is where a chat's Viewport is kept.
func viewportKey(chat int64) string { return fmt.Sprintf("viewport/%d", chat) }

func (c *Cache) SaveView(ctx context.Context, v model.Viewport, ls []model.MessageLayout) error {
	if v.AccountID != c.account {
		return errors.New("historycache: wrong viewport account")
	}
	if err := c.Put(ctx, viewportKey(v.ChatID), v); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	tx, e := c.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = c.saveHeights(ctx, tx, v, ls); e == nil {
		e = tx.Commit()
	}
	if e != nil {
		// The ids of environments made in it are gone with it.
		clear(c.envIDs)
	}
	return e
}

// mediaTouch is how long a small media goes between the times a read marks
// it used.
const mediaTouch = time.Hour

func (c *Cache) Media(ctx context.Context, key string) ([]byte, error) {
	c.mu.Lock()
	var b []byte
	var used int64
	e := c.db.QueryRowContext(ctx, `SELECT data, used FROM media WHERE key=?`, key).Scan(&b, &used)
	if now := time.Now(); e == nil && !c.readOnly && now.Sub(time.Unix(0, used)) > mediaTouch {
		// Read, it is used: SaveMedia evicts what was used longest ago.
		// Marked only when written, an avatar read every day went first,
		// to be downloaded again, as the files are not (mediaFiles).
		_, e = c.db.ExecContext(ctx, `UPDATE media SET used=? WHERE key=?`, now.UnixNano(), key)
	}
	c.mu.Unlock()
	if errors.Is(e, sql.ErrNoRows) {
		return c.fileMedia(key)
	}
	return b, e
}

// mediaBudget bounds the small media in the database: thumbnails, previews,
// avatars, stickers. The larger are files, which take what is left of the
// maximum of both (mediaLimit).
const mediaBudget = 64 << 20

func (c *Cache) SaveMedia(ctx context.Context, key string, b []byte) error {
	return c.SaveMediaKind(ctx, key, b, model.KindOfKey(key))
}

func (c *Cache) SaveMediaKind(ctx context.Context, key string, b []byte, kind model.MediaKind) error {
	c.mediaGate.RLock()
	defer c.mediaGate.RUnlock()
	if model.ClearedDuringDownload(ctx, key) {
		return nil
	}
	if len(b) > smallMedia {
		return c.saveFileMedia(key, b, kind)
	}
	if !c.mediaRoom(int64(len(b))) {
		return ErrFull
	}
	return c.roomy(func() error { return c.saveSmallMedia(ctx, key, b, kind) })
}

func (c *Cache) saveSmallMedia(ctx context.Context, key string, b []byte, kind model.MediaKind) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	// The table's size is counted once and then kept: summing it on every
	// write took longer the fuller it was, with the cache locked meanwhile.
	if e := c.countSmallLocked(ctx); e != nil {
		return e
	}
	var replaced int64
	if e := c.db.QueryRowContext(ctx, `SELECT length(data) FROM media WHERE key=?`, key).Scan(&replaced); e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	if _, e := c.db.ExecContext(ctx, `INSERT INTO media(key,data,used,object,kind) VALUES(?,?,?,?,?) ON CONFLICT(key) DO UPDATE SET data=excluded.data,used=excluded.used,object=excluded.object,kind=CASE WHEN media.kind=0 THEN excluded.kind ELSE media.kind END`, key, b, time.Now().UnixNano(), model.MediaObject(key), kind); e != nil {
		return e
	}
	c.mediaBytes += int64(len(b)) - replaced
	c.smallBytes.Store(c.mediaBytes)
	return c.evictSmallLocked(ctx)
}

// countSmallLocked counts the media in the table, unless they are.
func (c *Cache) countSmallLocked(ctx context.Context) error {
	if c.mediaBytes >= 0 {
		return nil
	}
	if e := c.db.QueryRowContext(ctx, `SELECT coalesce(sum(length(data)),0) FROM media`).Scan(&c.mediaBytes); e != nil {
		c.mediaBytes = -1
		return e
	}
	c.smallBytes.Store(c.mediaBytes)
	return nil
}

// evictSmallLocked drops the media of the table used longest ago when they
// are over their budget.
func (c *Cache) evictSmallLocked(ctx context.Context) error {
	if c.mediaBytes <= c.mediaBudget+c.mediaSlack || !c.refs.ready.Load() {
		return nil
	}
	// The oldest go until an eighth of the budget is free, so that the
	// writes after this one do not each evict again. Protected media stay
	// (refs.go), and those of chats kept for ever (retention.go): the
	// budget is soft for them, and what stays over it is the slack the
	// next eviction waits past.
	keep := c.mediaBudget - c.mediaBudget/8
	if _, e := c.db.ExecContext(ctx, `DELETE FROM media WHERE key IN (SELECT key FROM (SELECT key,SUM(length(data)) OVER (ORDER BY used DESC) AS total FROM media WHERE object IS NOT NULL AND object NOT IN (`+heldObjects+`)) WHERE total>?-(SELECT coalesce(sum(length(data)),0) FROM media WHERE object IS NULL OR object IN (`+heldObjects+`)))`, keep); e != nil {
		c.mediaBytes = -1
		return e
	}
	c.mediaBytes = -1
	_ = c.countSmallLocked(ctx)
	c.mediaSlack = max(0, c.mediaBytes-keep)
	return nil
}

// Page reads adjacent cached messages without requiring a Telegram connection.
// Page reads up to limit messages next to anchor, oldest first: before it
// when dir is negative, after it otherwise; only from the anchor's span (see
// Span), so a page never reaches across messages the cache lacks.
func (c *Cache) Page(ctx context.Context, chat int64, anchor, dir, limit int) ([]model.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	low, high, ok, e := c.bounds(ctx, chat, anchor)
	if e != nil || !ok {
		return nil, e
	}
	query := `SELECT payload FROM (SELECT id,payload FROM messages WHERE chat=? AND deleted!=1 AND id<? AND id>=? ORDER BY id DESC LIMIT ?) ORDER BY id`
	bound := low
	if dir > 0 {
		query = `SELECT payload FROM messages WHERE chat=? AND deleted!=1 AND id>? AND id<=? ORDER BY id LIMIT ?`
		bound = high
	}
	rows, e := c.db.QueryContext(ctx, query, chat, anchor, bound, limit)
	if e != nil {
		return nil, e
	}
	return readMessages(rows)
}

// photoWhere selects photos and videos. Payloads are JSON stored as BLOBs,
// which SQLite would read as JSONB without the cast. The partial index above
// uses the same expression, is built over existing rows when created, and is
// what makes a gallery query cheap in a large chat.
const photoWhere = `json_extract(CAST(payload AS TEXT),'$.Kind') IN (1,2)`

// gifWhere selects GIFs (model.MessageGIF), as photoWhere photos, with an
// index of its own.
const gifWhere = `json_extract(CAST(payload AS TEXT),'$.Kind')=7`

// One partial index serves both player queues and the video message strip.
const audioKind = `json_extract(CAST(payload AS TEXT),'$.Kind')`
const audioWhere = audioKind + ` IN (4,8,10)`

// Photos reads a page of cached photo messages next to anchor, oldest
// first: before it when dir is negative, after it otherwise.
func (c *Cache) Photos(ctx context.Context, chat int64, anchor, dir, limit int) ([]model.Message, error) {
	// A story's photo or video is the story's, which goes through stories
	// of its own (Stories); the index photoWhere has still serves.
	return c.gallery(ctx, photoWhere+` AND NOT (`+storyWhere+`)`, chat, anchor, dir, limit)
}

// storyWhere selects the messages carrying a story (model.Message.StoryOf),
// with an index of its own.
const storyWhere = `json_extract(CAST(payload AS TEXT),'$.StoryOf') IS NOT NULL`

// Stories reads a page of the cached messages carrying stories next to
// anchor, as Photos does photos.
func (c *Cache) Stories(ctx context.Context, chat int64, anchor, dir, limit int) ([]model.Message, error) {
	return c.gallery(ctx, storyWhere, chat, anchor, dir, limit)
}

// GIFs reads a page of cached GIFs next to anchor, as Photos does photos.
func (c *Cache) GIFs(ctx context.Context, chat int64, anchor, dir, limit int) ([]model.Message, error) {
	return c.gallery(ctx, gifWhere, chat, anchor, dir, limit)
}

// Rounds reads cached video messages, excluding ordinary voice recordings.
func (c *Cache) Rounds(ctx context.Context, chat int64, anchor, dir, limit int) ([]model.Message, error) {
	return c.gallery(ctx, audioWhere+" AND "+audioKind+"=10", chat, anchor, dir, limit)
}

func (c *Cache) Audio(ctx context.Context, chat int64, music bool, anchor, dir, limit int) ([]model.Message, error) {
	where := audioWhere + " AND " + audioKind + " IN (4,10)"
	if music {
		where = audioWhere + " AND " + audioKind + "=8"
	}
	return c.gallery(ctx, where, chat, anchor, dir, limit)
}

// gallery reads a page of the messages where selects next to anchor.
func (c *Cache) gallery(ctx context.Context, where string, chat int64, anchor, dir, limit int) ([]model.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	query := `SELECT payload FROM (SELECT id,payload FROM messages WHERE chat=? AND ` + where + ` AND deleted!=1 AND id<? ORDER BY id DESC LIMIT ?) ORDER BY id`
	if dir > 0 {
		query = `SELECT payload FROM messages WHERE chat=? AND ` + where + ` AND deleted!=1 AND id>? ORDER BY id LIMIT ?`
	}
	rows, e := c.db.QueryContext(ctx, query, chat, anchor, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []model.Message
	for rows.Next() {
		var b []byte
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		var m model.Message
		if e = json.Unmarshal(b, &m); e != nil {
			return nil, e
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (c *Cache) reconcile(ctx context.Context, chat int64, low, high int, keep []int) (removed []int, kept []model.Message, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, e := json.Marshal(keep)
	if e != nil {
		return nil, nil, e
	}
	if c.keepDeleted.Load() {
		tx, e := c.db.BeginTx(ctx, nil)
		if e != nil {
			return nil, nil, e
		}
		defer tx.Rollback()
		rows, e := tx.QueryContext(ctx, `SELECT id FROM messages WHERE chat=? AND deleted=0 AND payload IS NOT NULL AND id>=? AND id<=? AND id NOT IN (SELECT value FROM json_each(?))`, chat, low, high, string(b))
		if e != nil {
			return nil, nil, e
		}
		var ids []int
		for rows.Next() {
			var id int
			if e = rows.Scan(&id); e != nil {
				rows.Close()
				return nil, nil, e
			}
			ids = append(ids, id)
		}
		rows.Close()
		var kept []model.Message
		for _, id := range ids {
			m, ok, e := markDeleted(ctx, tx, chat, id)
			if e != nil {
				return nil, nil, e
			}
			if ok {
				kept = append(kept, m)
			}
		}
		if e = tx.Commit(); e != nil {
			return nil, nil, e
		}
		if len(kept) > 0 {
			// Their media may not download again: they are protected now.
			e = c.loadProtectedLocked()
		}
		return nil, kept, e
	}
	tx, e := c.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, nil, e
	}
	defer tx.Rollback()
	rows, e := tx.QueryContext(ctx, `UPDATE messages SET payload=NULL,deleted=1 WHERE chat=? AND deleted=0 AND id>=? AND id<=? AND id NOT IN (SELECT value FROM json_each(?)) RETURNING id`, chat, low, high, string(b))
	if e != nil {
		return nil, nil, e
	}
	var ids []int
	for rows.Next() {
		var id int
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return nil, nil, e
		}
		ids = append(ids, id)
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return nil, nil, e
	}
	for _, id := range ids {
		if _, e = tx.ExecContext(ctx, `DELETE FROM media_refs WHERE chat=? AND message=? AND source IN (0,2)`, chat, id); e != nil {
			return nil, nil, e
		}
	}
	return ids, nil, tx.Commit()
}

// KeysWithPrefix are the keys of the values Put keeps that start with
// prefix, which must not be empty: a set of them is read at once, rather
// than each value asked for.
func (c *Cache) KeysWithPrefix(ctx context.Context, prefix string) ([]string, error) {
	if prefix == "" {
		return nil, errors.New("historycache: empty prefix")
	}
	// The keys that start with prefix sort from it to the prefix whose
	// last byte is one more.
	end := prefix[:len(prefix)-1] + string(rune(prefix[len(prefix)-1]+1))
	c.mu.Lock()
	defer c.mu.Unlock()
	rows, err := c.db.QueryContext(ctx, `SELECT key FROM kv WHERE key>=? AND key<?`, prefix, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

// Count is how many messages of chat the cache holds, deleted ones, which it
// kept as markers, not counted.
func (c *Cache) Count(ctx context.Context, chat int64) (int, error) {
	return c.Have(ctx, chat, 0, math.MaxInt)
}

// Have is how many messages of chat in low..high the cache holds.
func (c *Cache) Have(ctx context.Context, chat int64, low, high int) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var n int
	err := c.db.QueryRowContext(ctx, `SELECT count(*) FROM messages WHERE chat=? AND id>=? AND id<=? AND deleted!=1 AND payload IS NOT NULL`, chat, low, high).Scan(&n)
	return n, err
}
