// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/securedb"
	"komarugram/internal/messenger/security"
)

func seedKeptFiles(t *testing.T, c *Cache) []byte {
	t.Helper()
	ctx := t.Context()
	c.SetKeep(true, true)
	if err := c.SaveMessages(ctx, []model.Message{withMedia(1, 5, "deleted", "photo/50"), withMedia(1, 6, "ordinary", "photo/60"), withMedia(1, 7, "edited", "photo/70")}); err != nil {
		t.Fatal(err)
	}
	after := withMedia(1, 7, "after", "photo/71")
	after.EditedAt = time.Unix(200, 0)
	if err := c.SaveMessages(ctx, []model.Message{after}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MarkDeleted(ctx, 1, []int{5}, nil); err != nil {
		t.Fatal(err)
	}
	waitRefs(t, c)
	data := randomMedia(MediaChunk+123, 17)
	for _, key := range []string{"photo/50/", "photo/60/", "photo/70/s"} {
		if err := c.SaveMedia(ctx, key, data); err != nil {
			t.Fatal(err)
		}
	}
	return data
}

func checkKeptFiles(t *testing.T, c *Cache, data []byte, encrypted bool) {
	t.Helper()
	if c.Encrypted() != encrypted {
		t.Fatal("wrong protection mode")
	}
	for _, key := range []string{"photo/50/", "photo/70/s"} {
		got, err := c.Media(t.Context(), key)
		if err != nil || !bytes.Equal(got, data) || !c.ProtectedMedia(key) {
			t.Fatalf("%s: %d bytes, %v", key, len(got), err)
		}
	}
	if b, err := c.Media(t.Context(), "photo/60/"); err != nil || b != nil {
		t.Fatal("ordinary file survived", err)
	}
	f, err := c.files()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(f.pathOf(f.nameOf("photo/50/"), 0))
	if err != nil || bytes.Contains(raw, data[:64]) == encrypted {
		t.Fatal("wrong encoding on disk", err)
	}
}

func TestKeptFilesFollowProtection(t *testing.T) {
	dir := t.TempDir()
	p, err := security.OpenPath(filepath.Join(dir, "security"), new(fakeTPM))
	if err != nil {
		t.Fatal(err)
	}
	p.SetUnmigration(func() error { return nil })
	c := openProtected(t, dir, p)
	defer c.Close()
	data := seedKeptFiles(t, c)
	// A sparse rendition, including a short tail in a second segment.
	size := int64(segmentChunks*MediaChunk + 17)
	file, err := c.MediaFile(t.Context(), "photo/50/s", size)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err = file.WriteChunk(segmentChunks, data[:17]); err != nil {
		t.Fatal(err)
	}
	if err = file.WriteChunk(1, data[:MediaChunk]); err != nil {
		t.Fatal(err)
	}
	for _, encrypt := range []bool{true, false, true} {
		if encrypt {
			err = p.Enable(t.Context(), "test")
		} else {
			err = p.Disable(t.Context(), "test")
		}
		if err != nil {
			t.Fatal(err)
		}
		checkKeptFiles(t, c, data, encrypt)
		if err = file.WriteChunk(0, data[:MediaChunk]); !errors.Is(err, errClosed) {
			t.Fatal("stale handle wrote to cache", err)
		}
		got, err := c.MediaFile(t.Context(), "photo/50/s", size)
		if err != nil {
			t.Fatal(err)
		}
		if got.Has(0) || got.Complete() {
			t.Fatal("hole became present")
		}
		for i, want := range map[int][]byte{1: data[:MediaChunk], segmentChunks: data[:17]} {
			b, err := got.ReadChunk(i, nil)
			if err != nil || !bytes.Equal(b, want) {
				t.Fatal("sparse chunk", i, err)
			}
		}
		got.Close()
	}
}

// Stop the inactive account migration at each publication boundary.
// A fresh manager must finish the transition on unlock without the
// original cache, callbacks or in-memory keys.
func TestKeptFilesRestart(t *testing.T) {
	for _, encrypt := range []bool{true, false} {
		for _, point := range []string{"staged", "old-moved", "installed", "published"} {
			name := "enable"
			if !encrypt {
				name = "disable"
			}
			t.Run(name+"/"+point, func(t *testing.T) {
				dir := t.TempDir()
				tpm := new(fakeTPM)
				open := func() *security.Manager {
					p, err := security.OpenPath(filepath.Join(dir, "security"), tpm)
					if err != nil {
						t.Fatal(err)
					}
					return p
				}
				p := open()
				if !encrypt {
					if err := p.Enable(t.Context(), "test"); err != nil {
						t.Fatal(err)
					}
				}
				media := filepath.Join(dir, "cache", "a")
				c, err := OpenWithMediaDir(filepath.Join(dir, "history"), media, "a", p)
				if err != nil {
					t.Fatal(err)
				}
				data := seedKeptFiles(t, c)
				if err := c.Close(); err != nil {
					t.Fatal(err)
				}
				m := c.migration(encrypt)
				stop := errors.New("interrupted")
				interrupt := func() error {
					var err error
					if encrypt {
						c.db, err = sql.Open("sqlite3", m.source)
					} else {
						c.db, err = securedb.Open(p, m.source, c.account)
					}
					if err != nil {
						return err
					}
					defer c.db.Close()
					stage := m.target + ".rekey"
					if err = m.stage(stage); err != nil {
						return err
					}
					switch point {
					case "staged":
						// A partial staging directory cannot be mistaken for a full copy.
						parts, err := filepath.Glob(filepath.Join(m.next, "*", "*-0"))
						if err != nil {
							return err
						}
						if len(parts) != 2 {
							return errors.New("expected two staged segments")
						}
						if err = os.Truncate(parts[0], 13); err != nil {
							return err
						}
					case "old-moved":
						if err = os.Rename(m.dir, m.old); err != nil {
							return err
						}
					case "installed", "published":
						if err = m.install(); err != nil {
							return err
						}
						if point == "published" {
							if err = os.Rename(stage, m.target); err != nil {
								return err
							}
							// A retry must not replace writes to a published database.
							var published *sql.DB
							if encrypt {
								published, err = securedb.Open(p, m.target, c.account)
							} else {
								published, err = sql.Open("sqlite3", m.target)
							}
							if err != nil {
								return err
							}
							defer published.Close()
							if _, err = published.Exec("INSERT INTO kv VALUES('after-switch', 'true')"); err != nil {
								return err
							}
						}
					}
					return stop
				}
				if encrypt {
					p.SetMigration(interrupt)
					err = p.Enable(t.Context(), "test")
				} else {
					p.SetUnmigration(interrupt)
					err = p.Disable(t.Context(), "test")
				}
				if !errors.Is(err, stop) {
					t.Fatal(err)
				}
				p = open()
				p.SetMigration(func() error { return ProtectFile(c.path, media, "a", p) })
				p.SetUnmigration(func() error { return UnprotectFile(c.path, media, "a", p) })
				if err = p.Unlock(t.Context(), "test"); err != nil {
					t.Fatal(err)
				}
				for _, path := range []string{m.old, m.next, m.source, m.target + ".rekey"} {
					if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("migration residue", path, err)
					}
				}
				reopened, err := OpenWithMediaDir(c.path, media, "a", p)
				if err != nil {
					t.Fatal(err)
				}
				defer reopened.Close()
				if point == "published" {
					var written bool
					if ok, err := reopened.Get(t.Context(), "after-switch", &written); err != nil || !ok || !written {
						t.Fatal("lost write to published database", err)
					}
				}
				checkKeptFiles(t, reopened, data, encrypt)
			})
		}
	}
}

// What cannot be read just now must not turn a protected file into a cache
// miss. The previous set and the decryption key stay for the retry.
func TestKeptFilesCopyError(t *testing.T) {
	dir := t.TempDir()
	p := protection(t, dir, true)
	p.SetUnmigration(func() error { return nil })
	c := openProtected(t, dir, p)
	defer c.Close()
	data := seedKeptFiles(t, c)
	f, err := c.files()
	if err != nil {
		t.Fatal(err)
	}
	// A directory in the segment's place does not open, and is not missing:
	// as a file whose permissions are gone, for root and on Windows too.
	path := f.pathOf(f.nameOf("photo/50/"), 0)
	if err = os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err = p.Disable(t.Context(), "test"); err == nil {
		t.Fatal("published without a file that could be read later")
	}
	if !p.Enabled() || !c.Encrypted() {
		t.Fatal("lost old protection")
	}
	m := c.migration(false)
	for _, file := range []string{m.target, m.target + ".rekey", m.next, m.old} {
		if _, err = os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(file, err)
		}
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(path+".away", path); err != nil {
		t.Fatal(err)
	}
	if err = p.Disable(t.Context(), "test"); err != nil {
		t.Fatal(err)
	}
	checkKeptFiles(t, c, data, false)
}

// Kept media whose files a crash cut short, or a cleaner of the cache
// directory took, are lost already: they must not keep the user out. Both
// switches go through, in an open cache and in one on the disk alone, and
// what can be read is kept.
func TestKeptFilesLost(t *testing.T) {
	for _, tc := range []struct {
		name string
		// whole tells whether the media photo/70 is untouched.
		whole bool
		harm  func(t *testing.T, c *Cache, f *mediaFiles)
	}{
		{"cut short", true, func(t *testing.T, _ *Cache, f *mediaFiles) {
			// Past the first chunk: the second is lost, the first is not.
			if err := os.Truncate(f.pathOf(f.nameOf("photo/50/"), 0), MediaChunk+100); err != nil {
				t.Fatal(err)
			}
		}},
		{"no header", true, func(t *testing.T, _ *Cache, f *mediaFiles) {
			if err := os.Truncate(f.pathOf(f.nameOf("photo/50/"), 0), 3); err != nil {
				t.Fatal(err)
			}
		}},
		{"segment gone", true, func(t *testing.T, _ *Cache, f *mediaFiles) {
			if err := os.Remove(f.pathOf(f.nameOf("photo/50/"), 0)); err != nil {
				t.Fatal(err)
			}
		}},
		{"cache wiped", false, func(t *testing.T, _ *Cache, f *mediaFiles) {
			if err := os.RemoveAll(f.dir); err != nil {
				t.Fatal(err)
			}
		}},
		{"another key's entry", true, func(t *testing.T, c *Cache, _ *mediaFiles) {
			c.mu.Lock()
			defer c.mu.Unlock()
			if _, err := c.db.Exec("INSERT INTO media_files(name,id,size,chunks,object) VALUES('00ff','photo/50/x',10,x'01','photo/50')"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		for _, encrypt := range []bool{true, false} {
			for _, live := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/encrypt=%v/live=%v", tc.name, encrypt, live), func(t *testing.T) {
					// Deriving the password's key is most of the time.
					t.Parallel()
					dir := t.TempDir()
					tpm := new(fakeTPM)
					open := func() *security.Manager {
						p, err := security.OpenPath(filepath.Join(dir, "security"), tpm)
						if err != nil {
							t.Fatal(err)
						}
						path := filepath.Join(dir, "history")
						p.SetMigration(func() error { return ProtectFile(path, "", "a", p) })
						p.SetUnmigration(func() error { return UnprotectFile(path, "", "a", p) })
						return p
					}
					p := open()
					if !encrypt {
						if err := p.Enable(t.Context(), "test"); err != nil {
							t.Fatal(err)
						}
					}
					c := openProtected(t, dir, p)
					data := seedKeptFiles(t, c)
					f, err := c.files()
					if err != nil {
						t.Fatal(err)
					}
					if !live {
						// Closed first: closing saves the index.
						if err := c.Close(); err != nil {
							t.Fatal(err)
						}
						if tc.name == "another key's entry" {
							c = openProtected(t, dir, p)
							tc.harm(t, c, f)
							if err := c.Close(); err != nil {
								t.Fatal(err)
							}
						} else {
							tc.harm(t, c, f)
						}
					} else {
						tc.harm(t, c, f)
					}
					if encrypt {
						err = p.Enable(t.Context(), "test")
					} else {
						err = p.Disable(t.Context(), "test")
					}
					if err != nil {
						t.Fatal("the switch failed for good:", err)
					}
					if live {
						if err := c.Close(); err != nil {
							t.Fatal(err)
						}
					}
					p = open()
					if encrypt {
						if err := p.Unlock(t.Context(), "test"); err != nil {
							t.Fatal("locked out:", err)
						}
					}
					c = openProtected(t, dir, p)
					defer c.Close()
					if c.Encrypted() != encrypt {
						t.Fatal("wrong protection mode")
					}
					b, err := c.Media(t.Context(), "photo/70/s")
					if err != nil || tc.whole != bytes.Equal(b, data) {
						t.Fatalf("the other kept photo: %d bytes, %v", len(b), err)
					}
					b, err = c.Media(t.Context(), "photo/50/")
					if err != nil || tc.name != "another key's entry" && b != nil {
						t.Fatalf("the harmed photo: %d bytes, %v", len(b), err)
					}
					if tc.name != "cut short" {
						return
					}
					file, err := c.MediaFile(t.Context(), "photo/50/", int64(len(data)))
					if err != nil {
						t.Fatal(err)
					}
					defer file.Close()
					if b, err := file.ReadChunk(0, nil); err != nil || !bytes.Equal(b, data[:MediaChunk]) || file.Has(1) {
						t.Fatal("the chunk that could be read is gone", err, file.Has(1))
					}
				})
			}
		}
	}
}

func TestKeptFilesBeforeBackfill(t *testing.T) {
	dir := t.TempDir()
	p, err := security.OpenPath(filepath.Join(dir, "security"), new(fakeTPM))
	if err != nil {
		t.Fatal(err)
	}
	c := openProtected(t, dir, p)
	data := seedKeptFiles(t, c)
	c.mu.Lock()
	err = c.putLocked(refsProgress, []byte("messages:0"))
	c.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Close(); err != nil {
		t.Fatal(err)
	}
	p.SetMigration(func() error { return ProtectFile(c.path, "", "a", p) })
	if err = p.Enable(t.Context(), "test"); err != nil {
		t.Fatal(err)
	}
	reopened := openProtected(t, dir, p)
	defer reopened.Close()
	if b, err := reopened.Media(t.Context(), "photo/60/"); err != nil || !bytes.Equal(b, data) {
		t.Fatal("discarded file before backfill", err)
	}
}
