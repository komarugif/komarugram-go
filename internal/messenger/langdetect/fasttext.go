// SPDX-License-Identifier: Unlicense OR MIT

//go:build !darwin || ios || !cgo

package langdetect

import (
	"context"
	"time"

	"komarugram/internal/messenger/wasmmodule"
	"komarugram/pkg/langid"
)

const maxText = langid.MaxText

// idle is how long the detector stays loaded after its last text.
const idle = 2 * time.Minute

type backend struct {
	d      *langid.Detector
	failed time.Time
	timer  *time.Timer
}

func (s *detector) identify(ctx context.Context, text string) (string, error) {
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
		lang = guesses[0].Language
	}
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
