// SPDX-License-Identifier: Unlicense OR MIT

package speech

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
	"time"

	"komarugram/internal/traffic"
	"komarugram/internal/webrelay"
)

// ErrBusy is returned for a model that is downloading already.
var ErrBusy = errors.New("speech: the model is downloading")

// ErrNoModel is returned where no model is chosen, or the one chosen is not
// on the disk.
var ErrNoModel = errors.New("speech: no model")

// maxUnpacked bounds a file unpacked: a model is some 40 MB.
const maxUnpacked = 128 << 20

// Kept is the name f is kept under: its hash is in the name, so that a newer one is
// told from it.
func (f File) Kept() string {
	name, ext := f.Name, filepath.Ext(f.Name)
	return strings.TrimSuffix(name, ext) + "." + f.SHA256[:12] + ext
}

// versions are the files of f on the disk, of whatever catalog.
func (s *Service) versions(f File) []string {
	entries, _ := os.ReadDir(s.dir)
	ext := filepath.Ext(f.Name)
	var out []string
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), strings.TrimSuffix(f.Name, ext)+".")
		if hash, end := strings.CutSuffix(rest, ext); ok && end && len(hash) == 12 && e.Type().IsRegular() {
			out = append(out, e.Name())
		}
	}
	return out
}

// kept is where f is on the disk, and whether it is the catalog's: one of an
// older catalog will do; "" for neither.
func (s *Service) kept(f File) (path string, current bool) {
	for _, name := range s.versions(f) {
		path = filepath.Join(s.dir, name)
		if name == f.Kept() {
			return path, true
		}
	}
	return path, false
}

// State is what there is of a model on the disk.
type State struct {
	Installed bool
	// Outdated is set when the catalog has a newer one.
	Outdated bool
}

// State tells of model m.
func (s *Service) State(m Model) State {
	path, current := s.kept(m.File)
	if path == "" {
		return State{}
	}
	for _, f := range s.catalog.helpers() {
		helper, same := s.kept(f)
		if helper == "" {
			return State{}
		}
		current = current && same
	}
	return State{Installed: true, Outdated: !current}
}

// DownloadSize is how much is to be downloaded for m: itself, and what all models
// need unless it is there.
func (s *Service) DownloadSize(m Model) int64 {
	var size int64
	for _, f := range s.missing(m) {
		size += f.Size
	}
	return size
}

func (s *Service) missing(m Model) []File {
	var out []File
	for _, f := range append(s.catalog.helpers(), m.File) {
		if _, current := s.kept(f); !current {
			out = append(out, f)
		}
	}
	return out
}

// Install downloads m and what it needs. progress, if not nil, is told the
// bytes read so far and how many there are.
func (s *Service) Install(ctx context.Context, m Model, progress func(done, total int64)) error {
	s.mu.Lock()
	if s.installing[m.ID] {
		s.mu.Unlock()
		return ErrBusy
	}
	s.installing[m.ID] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.installing, m.ID)
		s.mu.Unlock()
	}()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	files, total, done := s.missing(m), s.DownloadSize(m), int64(0)
	for _, f := range files {
		err := s.fetch(ctx, f, func(n int64) {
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

// fetch downloads f and unpacks it as it comes. It takes its place once it is
// whole and is what the catalog says; those of older catalogs go then.
func (s *Service) fetch(ctx context.Context, f File, read func(n int64)) error {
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

// replace puts the file at path in the place of f. The engine reads its files
// only as it is opened, under the same lock.
func (s *Service) replace(f File, path string) error {
	s.files.Lock()
	defer s.files.Unlock()
	if err := os.Rename(path, filepath.Join(s.dir, f.Kept())); err != nil {
		return err
	}
	for _, name := range s.versions(f) {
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

// Remove deletes m, and what all models need with the last of them.
func (s *Service) Remove(m Model) error {
	s.mu.Lock()
	busy := s.installing[m.ID]
	s.mu.Unlock()
	if busy {
		return ErrBusy
	}
	s.files.Lock()
	defer s.files.Unlock()
	remove := func(f File) error {
		for _, name := range s.versions(f) {
			if err := os.Remove(filepath.Join(s.dir, name)); err != nil {
				return err
			}
		}
		return nil
	}
	if err := remove(m.File); err != nil {
		return err
	}
	for _, other := range s.catalog.Models {
		if path, _ := s.kept(other.File); path != "" {
			return nil
		}
	}
	s.mu.Lock()
	downloading := len(s.installing) > 0
	s.mu.Unlock()
	if downloading {
		return nil
	}
	for _, f := range s.catalog.helpers() {
		if err := remove(f); err != nil {
			return err
		}
	}
	return nil
}

// newClient downloads the models: a large file may take long, but not to begin.
func newClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   20 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       30 * time.Second,
	}}
}
