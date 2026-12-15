// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"sync"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// peerColors are Telegram's colors of names and quotes from index 7
// (help.getPeerColors), by index, asked for once a session and kept for
// offline; the seven before them are the avatars' and are not asked for.
type peerColors struct {
	mu     sync.Mutex
	asked  bool
	colors map[int]peerColorSet
}

// peerColorSet is an index's colors, for a light theme and a dark one.
type peerColorSet struct {
	Light, Dark []uint32
}

const peerColorsKey = "peer-colors"

// colorOf is the color c tells, nil for none.
func colorOf(c tg.PeerColorClass) *model.PeerColor {
	switch c := c.(type) {
	case *tg.PeerColor:
		out := &model.PeerColor{Index: -1}
		if id, ok := c.GetColor(); ok {
			out.Index = id
		}
		out.Pattern, _ = c.GetBackgroundEmojiID()
		if out.Index < 0 && out.Pattern == 0 {
			return nil
		}
		return out
	case *tg.PeerColorCollectible:
		out := &model.PeerColor{Index: -1, Pattern: c.BackgroundEmojiID}
		out.Colors = append([]uint32{uint32(c.AccentColor) & 0xffffff}, rgbs(c.Colors)...)
		dark := c.DarkColors
		accent := c.AccentColor
		if da, ok := c.GetDarkAccentColor(); ok {
			accent = da
		}
		if len(dark) == 0 {
			dark = c.Colors
		}
		out.DarkColors = append([]uint32{uint32(accent) & 0xffffff}, rgbs(dark)...)
		return out
	}
	return nil
}

func rgbs(in []int) []uint32 {
	out := make([]uint32, len(in))
	for i, c := range in {
		out[i] = uint32(c) & 0xffffff
	}
	return out
}

// PeerColor implements model.PeerColorSource. A peer that chose a pattern
// but no color has its id's color, as in Telegram Desktop; an index from 7
// has its colors once Telegram told them, asked for here the first time.
func (s *Store) PeerColor(peer int64) (model.PeerColor, bool) {
	c := s.history
	c.mu.Lock()
	rec, ok := c.peers[peer]
	c.mu.Unlock()
	if !ok || rec.Color == nil {
		return model.PeerColor{}, false
	}
	out := *rec.Color
	if out.Index < 0 {
		out.Index = int(((peer % 7) + 7) % 7)
	}
	if out.Index >= 7 && len(out.Colors) == 0 {
		set, known := s.peerColorSet(out.Index)
		out.Colors, out.DarkColors = set.Light, set.Dark
		if !known {
			// The colors come; meanwhile the seventh's of its id.
			out.Index = int(((peer % 7) + 7) % 7)
		}
	}
	return out, true
}

// peerColorSet is the colors of index, if known; the first time, they are
// read from the cache and asked of Telegram, in the background.
func (s *Store) peerColorSet(index int) (peerColorSet, bool) {
	st := &s.peerColors
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.asked {
		st.asked = true
		go s.loadPeerColors()
	}
	set, ok := st.colors[index]
	return set, ok && len(set.Light) > 0
}

// loadPeerColors reads the colors kept, then asks Telegram for them.
func (s *Store) loadPeerColors() {
	defer crash.Recover("peer colors", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st := &s.peerColors
	if cache := s.historyCache(); cache != nil {
		var kept map[int]peerColorSet
		if ok, _ := cache.Get(ctx, peerColorsKey, &kept); ok {
			st.mu.Lock()
			if st.colors == nil {
				st.colors = kept
			}
			st.mu.Unlock()
			s.changed()
		}
	}
	s.history.mu.Lock()
	api := s.history.api
	s.history.mu.Unlock()
	if api == nil {
		st.mu.Lock()
		st.asked = false
		st.mu.Unlock()
		return
	}
	res, err := api.HelpGetPeerColors(ctx, 0)
	colors, ok := res.(*tg.HelpPeerColors)
	if err != nil || !ok {
		return
	}
	got := map[int]peerColorSet{}
	for _, option := range colors.Colors {
		set := peerColorSet{Light: colorSet(option.Colors), Dark: colorSet(option.DarkColors)}
		if len(set.Dark) == 0 {
			set.Dark = set.Light
		}
		got[option.ColorID] = set
	}
	st.mu.Lock()
	st.colors = got
	st.mu.Unlock()
	if cache := s.historyCache(); cache != nil {
		_ = cache.Put(ctx, peerColorsKey, got)
	}
	s.changed()
}

func colorSet(set tg.HelpPeerColorSetClass) []uint32 {
	if c, ok := set.(*tg.HelpPeerColorSet); ok {
		return rgbs(c.Colors)
	}
	return nil
}

// IsContact implements model.ContactSource.
func (s *Store) IsContact(user int64) bool {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.peers[user].Contact
}
