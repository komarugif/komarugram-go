// SPDX-License-Identifier: Unlicense OR MIT

// Package modelstore keeps the files of models that work on the device, as those
// that recognize speech and translate: the user downloads what they want of a
// catalog built in, pinned with sizes and hashes, and deletes it. Files are
// downloaded gzipped and kept unpacked.
//
// What is downloaded is a package, of a few files of its own; some files serve all
// packages of a store, and come with the first and go with the last.
package modelstore

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"komarugram/internal/traffic"
	"komarugram/internal/webrelay"
)

// ErrBusy is returned for a package that is downloading already.
var ErrBusy = errors.New("modelstore: it is downloading")

// maxUnpacked bounds a file unpacked: the largest is some 40 MB.
const maxUnpacked = 128 << 20

// File is a file of a catalog, gzipped as it is downloaded.
type File struct {
	// Name is what it is kept as, unpacked.
	Name string
	URL  string
	// Size and SHA256 are those of the file downloaded.
	Size   int64
	SHA256 string
}

// Kept is the name f is kept under: its hash is in the name, so that a newer one is
// told from it.
func (f File) Kept() string {
	name, ext := f.Name, filepath.Ext(f.Name)
	return strings.TrimSuffix(name, ext) + "." + f.SHA256[:12] + ext
}

// Package is what is downloaded at once.
type Package struct {
	ID    string
	Files []File
}

// State is what there is of a package on the disk.
type State struct {
	Installed bool
	// Outdated is set when the catalog has a newer one.
	Outdated bool
}

// Store is the files of a directory.
type Store struct {
	dir      string
	shared   []File
	packages []Package
	client   *http.Client

	// files is held while files are replaced or read.
	files sync.RWMutex

	mu         sync.Mutex
	installing map[string]bool
	// fetching has two packages wait for a file both need, not fetch it twice.
	fetching map[string]*sync.Mutex
}

// New is the store of dir, whose packages all need the shared files.
func New(dir string, shared []File, packages []Package) *Store {
	return &Store{dir: dir, shared: shared, packages: packages, client: newClient(), installing: map[string]bool{}, fetching: map[string]*sync.Mutex{}}
}

func (s *Store) pack(id string) (Package, bool) {
	for _, p := range s.packages {
		if p.ID == id {
			return p, true
		}
	}
	return Package{}, false
}

// Look is what was in the directory at a time.
type Look struct {
	s     *Store
	names []string
}

// Look reads the directory, once for all that is asked of the Look.
func (s *Store) Look() Look {
	entries, _ := os.ReadDir(s.dir)
	l := Look{s: s}
	for _, e := range entries {
		if e.Type().IsRegular() {
			l.names = append(l.names, e.Name())
		}
	}
	return l
}

// versions are the files of f there, of whatever catalog.
func (l Look) versions(f File) []string {
	ext := filepath.Ext(f.Name)
	var out []string
	for _, name := range l.names {
		rest, ok := strings.CutPrefix(name, strings.TrimSuffix(f.Name, ext)+".")
		if hash, end := strings.CutSuffix(rest, ext); ok && end && len(hash) == 12 {
			out = append(out, name)
		}
	}
	return out
}

// Path is where f is, and whether it is the catalog's: one of an older catalog will
// do; "" for neither.
func (l Look) Path(f File) (path string, current bool) {
	for _, name := range l.versions(f) {
		path = filepath.Join(l.s.dir, name)
		if name == f.Kept() {
			return path, true
		}
	}
	return path, false
}

// State tells of a package.
func (l Look) State(id string) State {
	p, ok := l.s.pack(id)
	if !ok {
		return State{}
	}
	all := true
	for _, files := range [][]File{p.Files, l.s.shared} {
		for _, f := range files {
			path, current := l.Path(f)
			if path == "" {
				return State{}
			}
			all = all && current
		}
	}
	return State{Installed: true, Outdated: !all}
}

// DownloadSize is how much is to be downloaded for a package: itself, and what all of
// them need unless it is there.
func (l Look) DownloadSize(id string) int64 {
	var size int64
	for _, f := range l.missing(id) {
		size += f.Size
	}
	return size
}

func (l Look) missing(id string) []File {
	p, _ := l.s.pack(id)
	var out []File
	for _, files := range [][]File{l.s.shared, p.Files} {
		for _, f := range files {
			if _, current := l.Path(f); !current {
				out = append(out, f)
			}
		}
	}
	return out
}

// Read calls read while no file is replaced or deleted.
func (s *Store) Read(read func() error) error {
	s.files.RLock()
	defer s.files.RUnlock()
	return read()
}

// Install downloads a package and what it needs. progress, if not nil, is told the
// bytes read so far and how many there are.
func (s *Store) Install(ctx context.Context, id string, progress func(done, total int64)) error {
	if _, ok := s.pack(id); !ok {
		return fmt.Errorf("modelstore: no %q", id)
	}
	s.mu.Lock()
	if s.installing[id] {
		s.mu.Unlock()
		return ErrBusy
	}
	s.installing[id] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.installing, id)
		s.mu.Unlock()
	}()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	look, done := s.Look(), int64(0)
	total := look.DownloadSize(id)
	for _, f := range look.missing(id) {
		err := s.fetchOnce(ctx, f, func(n int64) {
			done += n
			if progress != nil {
				progress(done, total)
			}
		})
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	return nil
}

// fetchOnce fetches f unless another package did while it waited.
func (s *Store) fetchOnce(ctx context.Context, f File, read func(n int64)) error {
	s.mu.Lock()
	turn := s.fetching[f.Kept()]
	if turn == nil {
		turn = new(sync.Mutex)
		s.fetching[f.Kept()] = turn
	}
	s.mu.Unlock()
	turn.Lock()
	defer turn.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, current := s.Look().Path(f); current {
		read(f.Size)
		return nil
	}
	return s.fetch(ctx, f, read)
}

// fetch downloads f and unpacks it as it comes. It takes its place once it is
// whole and is what the catalog says; those of older catalogs go then.
func (s *Store) fetch(ctx context.Context, f File, read func(n int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, webrelay.Address(f.URL), nil)
	if err != nil {
		return err
	}
	resp, err := traffic.Do(s.client, req, traffic.Resources)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	tmp, err := os.CreateTemp(s.dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	sum := sha256.New()
	body := &counted{r: io.TeeReader(io.LimitReader(resp.Body, f.Size+1), sum), read: read}
	unpacked, err := gzip.NewReader(body)
	if err != nil {
		return err
	}
	if n, err := io.Copy(tmp, io.LimitReader(unpacked, maxUnpacked+1)); err != nil {
		return err
	} else if n > maxUnpacked {
		return errors.New("the file is too large")
	}
	if _, err := io.Copy(io.Discard, body); err != nil {
		return err
	}
	if body.n != f.Size || hex.EncodeToString(sum.Sum(nil)) != f.SHA256 {
		return errors.New("the file is not the one the catalog describes")
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return s.replace(f, tmp.Name())
}

// replace puts the file at path in the place of f.
func (s *Store) replace(f File, path string) error {
	s.files.Lock()
	defer s.files.Unlock()
	if err := os.Rename(path, filepath.Join(s.dir, f.Kept())); err != nil {
		return err
	}
	for _, name := range s.Look().versions(f) {
		if name != f.Kept() {
			// One left takes some room, no more.
			_ = os.Remove(filepath.Join(s.dir, name))
		}
	}
	return nil
}

type counted struct {
	r    io.Reader
	n    int64
	read func(int64)
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if n > 0 {
		c.read(int64(n))
	}
	return n, err
}

// Remove deletes a package, and what all of them need with the last.
func (s *Store) Remove(id string) error {
	p, ok := s.pack(id)
	if !ok {
		return fmt.Errorf("modelstore: no %q", id)
	}
	s.mu.Lock()
	busy, downloading := s.installing[id], len(s.installing) > 0
	s.mu.Unlock()
	if busy {
		return ErrBusy
	}
	s.files.Lock()
	defer s.files.Unlock()
	look := s.Look()
	remove := func(files []File) error {
		for _, f := range files {
			for _, name := range look.versions(f) {
				if err := os.Remove(filepath.Join(s.dir, name)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := remove(p.Files); err != nil || downloading {
		return err
	}
	for _, other := range s.packages {
		if other.ID == id {
			continue
		}
		for _, f := range other.Files {
			if path, _ := look.Path(f); path != "" {
				return nil
			}
		}
	}
	return remove(s.shared)
}

// newClient downloads the files: a large one may take long, but not to begin.
func newClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   20 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       30 * time.Second,
	}}
}
