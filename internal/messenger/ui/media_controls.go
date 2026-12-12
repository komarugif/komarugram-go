// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"encoding/base64"
	"image/jpeg"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
	"komarugram/internal/mpris"
)

// MediaControls is what the desktop's media controls show and control, for
// the whole process: the music of every account (Music) and the video of
// every main window's media viewer, each a mediaSource, of which one is
// shown at a time, as Telegram Desktop's SystemMediaControlsManager shows
// its player or, while one plays, the viewer's video. It is the
// mpris.Player of internal/mpris, which asks it from a goroutine of its own:
// it reads the players under their own locks, and hands them what the
// desktop asks the same way, or through the window's next frame for what
// changes a window (docs/MPRIS.md).
type MediaControls struct {
	catalog func() localization.Catalog
	// changed tells the desktop's player to ask again; set once, before
	// any source, and read without a lock, as the players call it holding
	// theirs.
	changed atomic.Pointer[func()]

	mu      sync.Mutex
	sources []*mediaEntry
	// shown is the source shown last, key what it played then, and track
	// the number of that track.
	shown     *mediaEntry
	shownKey  model.MessageKey
	track     uint64
	lastTrack uint64
	// covers are the pictures of the tracks, as URLs, by cover ID; ""
	// for one that is loading or has none.
	covers map[string]string
}

// mediaSource is something that plays: an account's Music, a media viewer.
type mediaSource interface {
	// nowPlaying is what it plays now, in l; false for nothing.
	nowPlaying(l localization.Catalog) (nowPlaying, bool)
	// mediaDo does c to what it plays.
	mediaDo(c mpris.Command)
}

// nowPlaying is what a source plays: its state, but for the number of its
// track and its picture, which MediaControls gives.
type nowPlaying struct {
	key   model.MessageKey
	state mpris.State
	// coverID names the picture of what plays, "" for none, and cover
	// loads it.
	coverID string
	cover   func(context.Context) ([]byte, error)
}

type mediaEntry struct {
	source mediaSource
	// playing is whether it played when asked last, since when it began
	// to: of two playing, the one begun last is shown.
	playing bool
	since   time.Time
}

// NewMediaControls is the media controls of a process whose texts are in
// catalog.
func NewMediaControls(catalog func() localization.Catalog) *MediaControls {
	return &MediaControls{catalog: catalog, covers: map[string]string{}}
}

// SetChanged makes changed what tells the desktop's player that something
// changed. Call it before the windows open.
func (c *MediaControls) SetChanged(changed func()) {
	if c != nil {
		c.changed.Store(&changed)
	}
}

// poke tells the desktop's player that something changed. Any goroutine
// may call it, holding any lock.
func (c *MediaControls) poke() {
	if c == nil {
		return
	}
	if f := c.changed.Load(); f != nil {
		(*f)()
	}
}

// add shows what s plays when it is what plays last; adding it again does
// nothing.
func (c *MediaControls) add(s mediaSource) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if !slices.ContainsFunc(c.sources, func(e *mediaEntry) bool { return e.source == s }) {
		c.sources = append(c.sources, &mediaEntry{source: s})
	}
	c.mu.Unlock()
	c.poke()
}

// remove forgets s, as its window or its account closes.
func (c *MediaControls) remove(s mediaSource) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.sources = slices.DeleteFunc(c.sources, func(e *mediaEntry) bool { return e.source == s })
	if c.shown != nil && c.shown.source == s {
		c.shown = nil
	}
	c.mu.Unlock()
	c.poke()
}

// State is what plays: of the sources that play, the one begun last, or
// else the one that paused last.
func (c *MediaControls) State() mpris.State {
	c.mu.Lock()
	entries := slices.Clone(c.sources)
	c.mu.Unlock()
	l := c.catalog()
	now := time.Now()
	var best *mediaEntry
	var bestNow nowPlaying
	// Asked without the lock: a source takes its own.
	type asked struct {
		e   *mediaEntry
		now nowPlaying
		ok  bool
	}
	answers := make([]asked, 0, len(entries))
	for _, e := range entries {
		n, ok := e.source.nowPlaying(l)
		answers = append(answers, asked{e, n, ok})
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range answers {
		playing := a.ok && a.now.state.Status == mpris.Playing
		if playing && !a.e.playing {
			a.e.since = now
		}
		a.e.playing = playing
		if !a.ok {
			continue
		}
		if best == nil || better(a.e, a.now, best, bestNow) {
			best, bestNow = a.e, a.now
		}
	}
	if best == nil {
		c.shown, c.shownKey, c.track = nil, model.MessageKey{}, 0
		return mpris.State{}
	}
	if best != c.shown || bestNow.key != c.shownKey || c.track == 0 {
		c.lastTrack++
		c.shown, c.shownKey, c.track = best, bestNow.key, c.lastTrack
	}
	st := bestNow.state
	st.Track = c.track
	st.ArtURL = c.coverLocked(bestNow)
	return st
}

// better reports whether a, which plays an, is to be shown rather than b,
// which plays bn: what plays rather than what is paused, and of two that
// play, the one begun last.
func better(a *mediaEntry, an nowPlaying, b *mediaEntry, bn nowPlaying) bool {
	ap, bp := an.state.Status == mpris.Playing, bn.state.Status == mpris.Playing
	if ap != bp {
		return ap
	}
	return a.since.After(b.since)
}

// mediaCovers is how many pictures of tracks are kept, as data: URLs of a
// few tens of kilobytes each.
const mediaCovers = 8

// coverSide bounds the side of a picture of a track: the desktop's controls
// show it small.
const coverSide = 320

// coverLocked is the URL of n's picture, "" while it loads, which it
// starts to.
func (c *MediaControls) coverLocked(n nowPlaying) string {
	if n.coverID == "" || n.cover == nil {
		return ""
	}
	if url, ok := c.covers[n.coverID]; ok {
		return url
	}
	if len(c.covers) >= mediaCovers {
		clear(c.covers)
	}
	c.covers[n.coverID] = ""
	id, load := n.coverID, n.cover
	go func() {
		defer crash.Recover("media cover", nil)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		data, err := load(ctx)
		if err != nil || len(data) == 0 {
			return
		}
		url, err := coverURL(data)
		if err != nil {
			return
		}
		c.mu.Lock()
		if _, ok := c.covers[id]; ok {
			c.covers[id] = url
		}
		c.mu.Unlock()
		c.poke()
	}()
	return ""
}

// coverURL is picture data as a data: URL of a JPEG, as Telegram Desktop
// gives its MPRIS: no file to write, keep or remove.
func coverURL(data []byte) (string, error) {
	im, err := sendfiles.CoverThumbnail(data, coverSide)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, im, &jpeg.Options{Quality: 87}); err != nil {
		return "", err
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b.Bytes()), nil
}

// Do does what the desktop asks to what was shown last.
func (c *MediaControls) Do(cmd mpris.Command) {
	c.mu.Lock()
	var s mediaSource
	if c.shown != nil {
		s = c.shown.source
	}
	c.mu.Unlock()
	if s != nil {
		s.mediaDo(cmd)
	}
}

// mediaCover is the picture of m, its thumbnail, or the one it is sent
// with while it is: its ID, and what loads it from source.
func mediaCover(source model.ConversationStore, m model.Message) (string, func(context.Context) ([]byte, error)) {
	if m.Media == nil || source == nil {
		return "", nil
	}
	for _, thumb := range []*model.MessageMedia{m.Media.LocalPreview, m.Media.Thumbnail} {
		if thumb == nil {
			continue
		}
		target := m.WithMedia(thumb)
		target.Kind = model.MessagePhoto
		id := thumb.ID
		if id == "" {
			id = m.Media.ID + "/thumb"
		}
		return id, func(ctx context.Context) ([]byte, error) { return source.Media(ctx, target) }
	}
	if preview := m.Media.Preview; len(preview) > 0 && m.Kind == model.MessageMusic {
		return m.Media.ID + "/preview", func(context.Context) ([]byte, error) { return preview, nil }
	}
	return "", nil
}

// mediaRates are the speeds the desktop may choose, those of the speed
// menu.
const (
	mediaMinRate = 0.5
	mediaMaxRate = 2
)
