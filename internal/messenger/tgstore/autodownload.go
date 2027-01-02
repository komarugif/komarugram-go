// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"

	"github.com/gotd/td/tgerr"
)

const (
	// autoParallel is how many files download on their own at once: the
	// rest of the connections are for what the user waits for.
	autoParallel = 2
	// autoUnseen is how long after the last frame that showed a file its
	// turn still counts.
	autoUnseen = 2 * time.Second
	// autoRetry is how long after a failure a file shown is tried again.
	autoRetry = time.Minute
	// autoOffline is how long after one asked for offline: a connection
	// comes any moment.
	autoOffline = 5 * time.Second
)

var (
	errAutoOffline = errors.New("automatic download: offline")
	errAutoFull    = errors.New("automatic download: no room on the disk")
)

type autoState uint8

const (
	// autoChecking is a file the cache is asked about, which shows nothing.
	autoChecking autoState = iota
	autoWaiting
	autoLoading
	// autoDone is one there is nothing to do for: the cache has it, or
	// had it, and what was removed since is not brought back unasked.
	autoDone
	autoFailed
	autoCancelled
)

// autoFile is a video or a file seen by AutoDownload.
type autoFile struct {
	message model.Message
	state   autoState
	done    int64
	// seen is when a frame last showed it; again, when one that failed may
	// be tried.
	seen, again time.Time
	cancel      context.CancelFunc
}

// autoDownloads are the files that download into the cache on their own.
type autoDownloads struct {
	policy   atomic.Pointer[model.AutoPolicy]
	revision atomic.Uint64
	mu       sync.Mutex
	// files are by media id; turn holds a slot for each downloading.
	files map[string]*autoFile
	turn  chan struct{}
}

// SetAutoPolicy sets which media download on their own; what is on its way
// and no longer allowed stops.
func (s *Store) SetAutoPolicy(p model.AutoPolicy) {
	a := &s.auto
	if old := a.policy.Swap(&p); old != nil && *old == p {
		return
	}
	a.revision.Add(1)
	a.mu.Lock()
	for id, f := range a.files {
		if f.state <= autoLoading && !s.autoAllows(f.message) {
			f.cancel()
			delete(a.files, id)
		}
	}
	a.mu.Unlock()
	s.changed()
}

// AutoRevision implements model.AutoRevision.
func (s *Store) AutoRevision() uint64 { return s.auto.revision.Load() }

// autoRule is the rule of chat; ok is false where none applies: of no chat,
// or with no policy set.
func (s *Store) autoRule(chat int64) (rule model.AutoRule, ok bool) {
	policy := s.auto.policy.Load()
	if policy == nil || chat == 0 {
		return rule, false
	}
	switch {
	case chat > 0:
		return policy[model.AutoPrivate], true
	case channelChat(chat):
		c := s.history
		c.mu.Lock()
		broadcast := c.peers[chat].Rights.Broadcast
		c.mu.Unlock()
		if broadcast {
			return policy[model.AutoChannels], true
		}
	}
	return policy[model.AutoGroups], true
}

// autoAllows tells whether the media of m download on their own.
func (s *Store) autoAllows(m model.Message) bool {
	if m.TimedMedia() || m.ExpiredMedia() {
		return false
	}
	rule, ok := s.autoRule(m.Key.ChatID)
	return !ok || rule.Allows(m.Kind, m.Media)
}

// AutoDownload implements model.AutoDownloader. What was sent from here, which
// has a preview of its own, does not come back on its own.
func (s *Store) AutoDownload(m model.Message, start bool) (done, total int64, ok bool) {
	if m.TimedMedia() {
		return 0, 0, false
	}
	if m.Media == nil || m.Media.Size <= 0 || m.Local() || m.Media.LocalPreview != nil || m.Kind != model.MessageVideo && m.Kind != model.MessageFile && (m.Kind != model.MessageGIF || m.Media.Whole()) {
		return 0, 0, false
	}
	rule, ok := s.autoRule(m.Key.ChatID)
	if !ok || !rule.Allows(m.Kind, m.Media) {
		return 0, 0, false
	}
	a := &s.auto
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	f := a.files[m.Media.ID]
	if f == nil || f.state == autoFailed && now.After(f.again) {
		if !start || s.diskFull.Load() {
			return 0, 0, false
		}
		if a.files == nil {
			a.files, a.turn = map[string]*autoFile{}, make(chan struct{}, autoParallel)
		}
		ctx, cancel := context.WithCancel(context.Background())
		f = &autoFile{message: m, cancel: cancel}
		a.files[m.Media.ID] = f
		go s.autoRun(ctx, f)
	}
	f.seen = now
	return f.done, m.Media.Size, f.state == autoWaiting || f.state == autoLoading
}

// CancelAutoDownload implements model.AutoDownloader.
func (s *Store) CancelAutoDownload(m model.Message) {
	if m.Media == nil {
		return
	}
	a := &s.auto
	a.mu.Lock()
	defer a.mu.Unlock()
	if f := a.files[m.Media.ID]; f != nil && f.state <= autoLoading {
		f.state = autoCancelled
		f.cancel()
	}
}

// stopAuto ends the downloads on their way: the account goes offline. They
// start again when shown online.
func (s *Store) stopAuto() {
	a := &s.auto
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, f := range a.files {
		if f.state <= autoLoading || f.state == autoFailed {
			f.cancel()
			delete(a.files, id)
		}
	}
}

// autoSet moves f to state, unless it was cancelled or dropped meanwhile.
func (s *Store) autoSet(ctx context.Context, f *autoFile, state autoState) bool {
	a := &s.auto
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil || f.state > autoLoading {
		return false
	}
	f.state = state
	return true
}

// autoRun downloads f, once the cache is found to lack it and its turn has
// come.
func (s *Store) autoRun(ctx context.Context, f *autoFile) {
	defer f.cancel()
	defer s.changed()
	fail := func(err error) {
		wait := autoRetry
		if flood, ok := tgerr.AsFloodWait(err); ok {
			wait = max(wait, flood)
		} else if errors.Is(err, errAutoOffline) {
			wait = autoOffline
		}
		a := &s.auto
		a.mu.Lock()
		defer a.mu.Unlock()
		if ctx.Err() == nil && f.state <= autoLoading {
			f.state, f.again = autoFailed, time.Now().Add(wait)
		}
	}
	defer crash.Recover("automatic download", func(p *crash.Panic) { fail(p) })
	lacks, err := s.autoLacks(ctx, f.message)
	if err != nil {
		fail(err)
		return
	}
	if !lacks {
		s.autoSet(ctx, f, autoDone)
		return
	}
	if !s.autoSet(ctx, f, autoWaiting) {
		return
	}
	// The frame that shows it waiting asks again, and so keeps its turn.
	s.changed()
	a := &s.auto
	select {
	case a.turn <- struct{}{}:
		defer func() { <-a.turn }()
	case <-ctx.Done():
		return
	}
	a.mu.Lock()
	if time.Since(f.seen) > autoUnseen {
		// Scrolled past: it asks again when it is back.
		if a.files[f.message.Media.ID] == f {
			delete(a.files, f.message.Media.ID)
		}
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	if !s.autoSet(ctx, f, autoLoading) {
		return
	}
	if err := s.autoFetch(ctx, f); err != nil {
		fail(err)
		return
	}
	s.autoSet(ctx, f, autoDone)
}

// autoLacks tells whether m is to be downloaded: neither the cache has it nor
// the user's downloads, and it does not take the place of most of the rest.
func (s *Store) autoLacks(ctx context.Context, m model.Message) (bool, error) {
	c := s.history
	c.mu.Lock()
	cache, pool := c.cache, c.pool
	c.mu.Unlock()
	if cache == nil || pool == nil {
		return false, errAutoOffline
	}
	if whole, err := cache.MediaWhole(ctx, m.Media.ID); err != nil || whole {
		return false, err
	}
	if d, ok, err := cache.DownloadOf(ctx, m.Media.ID); err != nil {
		return false, err
	} else if ok && d.Size == m.Media.Size && downloadState(d) == model.DownloadPresent {
		return false, nil
	}
	limit := cache.MediaLimit()
	return limit == model.NoMediaLimit || m.Media.Size <= limit/2, nil
}

// autoFetch reads the medium of f through its stream, which keeps each part
// in the cache; the parts there already are passed over.
func (s *Store) autoFetch(ctx context.Context, f *autoFile) error {
	r, size, closeStream, err := s.MediaStream(ctx, f.message)
	if err != nil {
		return err
	}
	defer closeStream()
	stream, _ := r.(*rangeReader)
	if stream != nil && stream.file.MediaFile == nil {
		// Nothing would keep what came.
		return errors.New("automatic download: the cache failed")
	}
	buf := make([]byte, streamPartSize)
	for off := int64(0); off < size; off += streamPartSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.diskFull.Load() {
			return errAutoFull
		}
		n := min(int64(streamPartSize), size-off)
		if stream == nil || !stream.file.has(int(off/streamPartSize)) {
			if _, err := r.ReadAt(buf[:n], off); err != nil && !(errors.Is(err, io.EOF) && off+n == size) {
				return err
			}
		}
		s.auto.mu.Lock()
		f.done = off + n
		s.auto.mu.Unlock()
	}
	return nil
}
