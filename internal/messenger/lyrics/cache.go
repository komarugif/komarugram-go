// SPDX-License-Identifier: Unlicense OR MIT

package lyrics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// Cache is the account's existing encrypted key/value store when available.
type Cache interface {
	Get(context.Context, string, any) (bool, error)
	Put(context.Context, string, any) error
}

var ErrConsent = errors.New("online lyrics disabled")

type Result struct {
	Song      Song
	Recording Recording
	Choices   []Recording
	Err       error
}

type cachedChoice struct {
	Track     string
	Expires   time.Time
	Recording Recording
}
type cachedText struct {
	ISRC    string
	Expires time.Time
	Text    string
}

// Fixed slots cap storage; full identities distinguish collisions. Multiple
// Telegram documents can point to the same recording and share its lyrics.
func (c *Client) Lookup(ctx context.Context, t Track, cache Cache, online bool, choice *Recording) Result {
	hash := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%s\x00%d", t.MediaID, normalize(t.Artist), normalize(t.Title), t.Duration.Round(time.Second))))
	fingerprint := hex.EncodeToString(hash[:])
	slot := fmt.Sprintf("lyrics/lrc.red/choice/%02x", hash[0]%128)
	keepSelection := true
	if choice == nil && cache != nil {
		var entry cachedChoice
		if ok, _ := cache.Get(ctx, slot, &entry); ok && entry.Track == fingerprint && time.Now().Before(entry.Expires) {
			if entry.Recording.ISRC == "" {
				return Result{Err: ErrMissing}
			}
			if entry.Recording.URL() != "" {
				choice = &entry.Recording
				keepSelection = false
			}
		}
	}
	keepChoice := func(r Recording, expires time.Time) {
		if cache != nil && ctx.Err() == nil {
			_ = cache.Put(ctx, slot, cachedChoice{fingerprint, expires, r})
		}
	}
	var result Result
	if choice == nil {
		if !online {
			return Result{Err: ErrConsent}
		}
		hits, exact, err := c.Search(ctx, t)
		if err != nil {
			if errors.Is(err, ErrMissing) {
				keepChoice(Recording{}, time.Now().Add(30*time.Minute))
			}
			return Result{Err: err}
		}
		result.Choices = hits
		if !exact {
			return result
		}
		choice = &hits[0]
	}
	if choice.URL() == "" {
		return Result{Err: ErrMissing}
	}
	idHash := sha256.Sum256([]byte(choice.ISRC))
	textSlot := fmt.Sprintf("lyrics/lrc.red/lrc/%02x", idHash[0]%128)
	if cache != nil {
		var entry cachedText
		if ok, _ := cache.Get(ctx, textSlot, &entry); ok && entry.ISRC == choice.ISRC && time.Now().Before(entry.Expires) {
			if song := Parse(entry.Text); song.hasText() {
				if keepSelection {
					keepChoice(*choice, entry.Expires)
				}
				result.Recording, result.Song = *choice, song
				return result
			}
		}
	}
	if !online {
		return Result{Err: ErrConsent}
	}
	text, err := c.Text(ctx, *choice)
	if err != nil {
		result.Err = err
		return result
	}
	expires := time.Now().Add(30 * 24 * time.Hour)
	if cache != nil && ctx.Err() == nil {
		if err := cache.Put(ctx, textSlot, cachedText{choice.ISRC, expires, text}); err == nil {
			keepChoice(*choice, expires)
		}
	}
	result.Song, result.Recording = Parse(text), *choice
	return result
}
