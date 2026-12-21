// SPDX-License-Identifier: Unlicense OR MIT

// Package langdetect tells the language of a message for the automatic
// translation of the feed and the chats (docs/TRANSLATION.md).
// All windows and accounts share a cache of detection results.
package langdetect

import (
	"context"
	"hash/maphash"
	"strings"
	"sync"
	"unicode/utf8"
)

// MinProbability is the least probability of a language told: a text
// below it, a word or a name say, is of no language known, and counts as
// neither translatable nor not, as Telegram for Android counts its
// unknown texts.
const MinProbability = 0.5

// cacheSize bounds the languages kept by text: a chat asked again as it
// scrolls back finds them there.
const cacheSize = 4096

var shared = &detector{}

// Detect tells the language of text, a Telegram code ("en", "ru", "zh"),
// or "" when it cannot tell.
func Detect(ctx context.Context, text string) (string, error) {
	return shared.detect(ctx, text)
}

type detector struct {
	mu sync.Mutex
	backend
	seed  maphash.Seed
	cache map[uint64]string
}

func (s *detector) detect(ctx context.Context, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil
	}
	if len(text) > maxText {
		cut := maxText
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.cache == nil {
		s.seed = maphash.MakeSeed()
		s.cache = make(map[uint64]string)
	}
	key := maphash.String(s.seed, text)
	if lang, ok := s.cache[key]; ok {
		return lang, nil
	}
	lang, err := s.identify(ctx, text)
	if err != nil {
		return "", err
	}
	lang = Normalize(lang)
	if len(s.cache) >= cacheSize {
		clear(s.cache)
	}
	s.cache[key] = lang
	return lang, nil
}

// Normalize turns a detector code, or one a client sends, into the one
// Telegram translates by: Hebrew's old "iw" is "he", the Norwegians are
// "no", Serbo-Croatian is Serbian, a region is dropped ("zh-CN", "pt_BR").
func Normalize(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	if i := strings.IndexAny(code, "-_"); i > 0 {
		code = code[:i]
	}
	switch code {
	case "iw":
		return "he"
	case "nb", "nn":
		return "no"
	case "sh":
		return "sr"
	case "fil":
		return "tl"
	case "in":
		return "id"
	case "ji":
		return "yi"
	}
	return code
}
