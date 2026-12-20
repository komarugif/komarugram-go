// SPDX-License-Identifier: Unlicense OR MIT

// Package langdetect tells the language of a message for the automatic
// translation of the feed and the chats (docs/TRANSLATION.md). It shares
// one detector, fastText's lid.176 in pkg/langid, among the windows and
// accounts of the process: the module is fetched and the model loaded on
// the first text, and the instance goes after a while without texts, as
// memory is a feature.
package langdetect

import (
	"context"
	"hash/maphash"
	"strings"
	"sync"
	"time"

	"komarugram/internal/messenger/wasmmodule"
	"komarugram/pkg/langid"
)

// MinProbability is the least probability of a language told: a text
// below it, a word or a name say, is of no language known, and counts as
// neither translatable nor not, as Telegram for Android counts its
// unknown texts.
const MinProbability = 0.5

// idle is how long the detector stays loaded after its last text.
const idle = 2 * time.Minute

// cacheSize bounds the languages kept by text: a chat asked again as it
// scrolls back finds them there.
const cacheSize = 4096

var shared = &detector{}

// Detect tells the language of text, a Telegram code ("en", "ru", "zh"),
// or "" when it cannot tell. An error is the detector's: the module could
// not be fetched or failed.
func Detect(ctx context.Context, text string) (string, error) {
	return shared.detect(ctx, text)
}

type detector struct {
	mu     sync.Mutex
	d      *langid.Detector
	failed time.Time
	timer  *time.Timer
	seed   maphash.Seed
	cache  map[uint64]string
}

func (s *detector) detect(ctx context.Context, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil
	}
	if len(text) > langid.MaxText {
		text = text[:langid.MaxText]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache == nil {
		s.seed = maphash.MakeSeed()
		s.cache = make(map[uint64]string)
	}
	key := maphash.String(s.seed, text)
	if lang, ok := s.cache[key]; ok {
		return lang, nil
	}
	if s.d == nil {
		// A module that could not be fetched is not asked for again on
		// every text: offline, each would wait for the network.
		if !s.failed.IsZero() && time.Since(s.failed) < time.Minute {
			return "", errUnavailable
		}
		module, err := wasmmodule.LangID.Load(ctx)
		if err == nil {
			s.d, err = langid.New(ctx, module)
		}
		if err != nil {
			if ctx.Err() == nil {
				s.failed = time.Now()
			}
			return "", err
		}
		s.failed = time.Time{}
	}
	s.arm()
	guesses, err := s.d.Detect(ctx, text, 1)
	if err != nil {
		return "", err
	}
	lang := ""
	if len(guesses) > 0 && guesses[0].Probability >= MinProbability {
		lang = Normalize(guesses[0].Language)
	}
	if len(s.cache) >= cacheSize {
		clear(s.cache)
	}
	s.cache[key] = lang
	return lang, nil
}

// arm closes the detector after idle without texts. The caller holds
// s.mu.
func (s *detector) arm() {
	if s.timer != nil {
		s.timer.Reset(idle)
		return
	}
	s.timer = time.AfterFunc(idle, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.d != nil {
			s.d.Close()
			s.d = nil
		}
		s.timer = nil
	})
}

type unavailable struct{}

func (unavailable) Error() string { return "language detector unavailable" }

var errUnavailable error = unavailable{}

// Normalize turns a code of lid.176, or one a client sends, into the one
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
