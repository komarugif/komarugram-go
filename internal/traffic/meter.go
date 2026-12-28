// SPDX-License-Identifier: Unlicense OR MIT

// Package traffic counts application payload across the messenger process.
// Only counters and their start date are written to each account directory.
package traffic

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/filelock"
)

// Category values index the saved counters. Append new categories at the end.
type Category int

const (
	Telegram Category = iota
	Files
	CDN
	Service
	Web
	Resources
	categories
)

type Bytes struct{ Sent, Received int64 }
type Counts [categories]Bytes

func (c Counts) Total() (t Bytes) {
	for _, b := range c {
		t.Sent += b.Sent
		t.Received += b.Received
	}
	return t
}

type Snapshot struct {
	Since  time.Time
	Counts Counts
	// Shared is already included in Counts in the all-accounts view.
	Shared                  Bytes `json:"-"`
	Mixed, Unsaved, Missing bool  `json:"-"`
}

// Shared covers sign-in before an account is known and app-wide assets.
const Shared = "@app"

var App = New()

type period struct {
	data  Snapshot
	path  string
	dirty bool
	// delta is what of data was not saved yet, and reset is set when nothing
	// saved before counts any more; seen is the file as it was read or
	// written last. They are for a shared meter.
	delta Counts
	reset bool
	seen  os.FileInfo
}

type Meter struct {
	mu      sync.Mutex
	periods map[string]*period
	// Only the writer and account removal wait on disk.
	disk   sync.Mutex
	wake   chan struct{}
	shared bool
}

func New() *Meter { return &Meter{periods: make(map[string]*period)} }

// Share has the meter add what it counts to the files, not replace them, for a
// process that may run beside another one: the messenger with windows and the
// one in a terminal count for the same accounts. It is called before Start.
func (m *Meter) Share() { m.shared = true }

// Register loads even inactive accounts. Never create an account directory
// here: its owner alone creates and removes it.
func (m *Meter) Register(id, dir string, now time.Time) {
	p := &period{data: Snapshot{Since: now}}
	if dir != "" {
		p.path = filepath.Join(dir, "network.json")
		saved, info, err := load(p.path)
		if err == nil {
			p.data, p.seen = saved, info
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			// Preserve a file we could not read.
			log.Printf("network statistics unavailable: %v", err)
			p.path = ""
			p.data.Unsaved = true
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.periods[id] == nil {
		m.periods[id] = p
	}
}

func (m *Meter) Remove(id string) {
	m.disk.Lock()
	defer m.disk.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.periods, id)
}

func (c *Counts) add(delta Counts) {
	for k, b := range delta {
		c[k].Sent += b.Sent
		c[k].Received += b.Received
	}
}

func (m *Meter) Snapshot(id string, all bool) Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !all {
		if p := m.periods[id]; p != nil {
			return p.data
		}
		return Snapshot{Missing: true}
	}
	var s Snapshot
	for key, p := range m.periods {
		if key == Shared {
			s.Shared = p.data.Counts.Total()
		}
		s.Counts.add(p.data.Counts)
		s.Unsaved = s.Unsaved || p.data.Unsaved
		if !s.Since.IsZero() && !s.Since.Truncate(time.Minute).Equal(p.data.Since.Truncate(time.Minute)) {
			s.Mixed = true
		}
		if s.Since.IsZero() || p.data.Since.Before(s.Since) {
			s.Since = p.data.Since
		}
	}
	s.Missing = s.Since.IsZero()
	return s
}

// Add commits a whole message. A concurrent reset cannot split a container
// between periods. Late traffic of a removed account is discarded.
func (m *Meter) Add(id string, delta Counts) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.periods[id]; p != nil {
		p.data.Counts.add(delta)
		p.delta.add(delta)
		p.dirty = true
	}
}

func (m *Meter) Reset(id string, all bool, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, p := range m.periods {
		if all || key == id {
			p.data = Snapshot{Since: now, Unsaved: p.data.Unsaved}
			p.delta, p.reset = Counts{}, true
			p.dirty = true
		}
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Start starts a single writer for periodic checkpoints and immediate
// resets. Stop it before releasing the process's instance lock.
func (m *Meter) Start(dir string) func() {
	m.Register(Shared, dir, time.Now())
	wake := make(chan struct{}, 1)
	m.mu.Lock()
	m.wake = wake
	m.mu.Unlock()
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		defer crash.Recover("network statistics", func(*crash.Panic) {
			m.mu.Lock()
			defer m.mu.Unlock()
			for _, p := range m.periods {
				p.data.Unsaved = true
			}
		})
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
			case <-wake:
			case <-quit:
				m.flush()
				return
			}
			m.flush()
		}
	}()
	return sync.OnceFunc(func() { close(quit); <-done })
}

func (m *Meter) flush() {
	m.disk.Lock()
	defer m.disk.Unlock()
	if m.shared {
		m.merge()
		return
	}
	m.mu.Lock()
	pending := make(map[*period]Snapshot)
	for _, p := range m.periods {
		if p.dirty && p.path != "" {
			pending[p] = p.data
			p.dirty = false
		}
	}
	m.mu.Unlock()
	for p, data := range pending {
		err := save(p.path, data)
		m.mu.Lock()
		p.data.Unsaved = err != nil
		p.dirty = p.dirty || err != nil
		m.mu.Unlock()
	}
}

// merge is flush of a shared meter: it adds what was counted to the files, and
// takes what another process has. m.disk must be held.
func (m *Meter) merge() {
	m.mu.Lock()
	periods := make([]*period, 0, len(m.periods))
	for _, p := range m.periods {
		if p.path != "" {
			periods = append(periods, p)
		}
	}
	m.mu.Unlock()
	for _, p := range periods {
		m.mergePeriod(p)
	}
}

func (m *Meter) mergePeriod(p *period) {
	m.mu.Lock()
	dirty, seen := p.dirty, p.seen
	m.mu.Unlock()
	if !dirty {
		info, err := os.Stat(p.path)
		if err != nil || seen != nil && os.SameFile(seen, info) && seen.ModTime().Equal(info.ModTime()) && seen.Size() == info.Size() {
			return
		}
	}
	// To read it takes a turn too: Windows replaces no file that is being read.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	unlock, err := filelock.Wait(ctx, p.path+".lock")
	if err != nil {
		unlock = func() {}
	}
	defer unlock()
	if !dirty {
		saved, info, err := load(p.path)
		m.mu.Lock()
		defer m.mu.Unlock()
		if err == nil && !p.reset {
			saved.Counts.add(p.delta)
			p.data, p.seen = saved, info
		}
		return
	}
	saved, _, err := load(p.path)
	m.mu.Lock()
	// What comes meanwhile is of the next time.
	delta, reset, next := p.delta, p.reset, p.data
	p.delta, p.reset, p.dirty = Counts{}, false, false
	m.mu.Unlock()
	switch {
	case err == nil && !reset:
		saved.Counts.add(delta)
		next = saved
	case err != nil && !errors.Is(err, os.ErrNotExist):
		// Preserve a file we could not read.
		log.Printf("network statistics unavailable: %v", err)
	}
	if err == nil || errors.Is(err, os.ErrNotExist) {
		err = save(p.path, next)
	}
	info, _ := os.Stat(p.path)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		// A reset meanwhile leaves nothing of what was counted before it.
		if !p.reset {
			p.delta.add(delta)
			p.reset = reset
		}
		p.data.Unsaved, p.dirty = true, true
		return
	}
	if !p.reset {
		next.Counts.add(p.delta)
		p.data = next
	}
	p.data.Unsaved, p.seen = false, info
}

// load reads the statistics saved at path.
func load(path string) (saved Snapshot, info os.FileInfo, err error) {
	if info, err = os.Stat(path); err != nil {
		return saved, nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return saved, nil, err
	}
	if err = json.Unmarshal(b, &saved); err == nil && saved.Since.IsZero() {
		err = errors.New("missing start date")
	}
	return saved, info, err
}

func save(path string, s Snapshot) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
