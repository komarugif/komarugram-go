// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"komarugram/internal/messenger/preferences"
	"komarugram/pkg/sandbox"
)

// TestMain gives the themes of the tests the fonts the environment names
// (KOMARUGRAM_FONT and the others of internal/messenger/fonts), so that a
// render test shows a font without the settings. No test opens the
// browser: the links they click are only noted.
func TestMain(m *testing.M) {
	// The same hours on every machine. Before the first test, as goroutines
	// one leaves behind may still read the clock in the next.
	time.Local = time.UTC
	// The tests run close together, and often in a virtual machine: the
	// decoders of stickers and sound get the limit of a machine that draws
	// on the CPU (sandbox.FrameSlow).
	sandbox.SetSoftwareRendered(true)
	applyFonts(preferences.Fonts{}, nil)
	openBrowser = func(target string) error {
		browserOpened.Store(target)
		return nil
	}
	fetchSmall = func(context.Context, string) ([]byte, error) { return nil, errors.New("tests reach no server") }
	detectLanguage = scriptLanguage
	// Nothing a test saves lands in the downloads or the pictures of the
	// one who runs it.
	saved, err := os.MkdirTemp("", "komarugram-ui-saved-")
	if err != nil {
		panic(err)
	}
	downloadsDir = func() string { return filepath.Join(saved, "Downloads") }
	picturesDir = func() string { return filepath.Join(saved, "Pictures") }
	code := m.Run()
	os.RemoveAll(saved)
	os.Exit(code)
}

// browserOpened is the last link a test would have opened in the browser.
var browserOpened atomic.Value

// scriptLanguage stands for the detector in the tests: Cyrillic is
// Russian, Latin letters English, anything else no language told.
func scriptLanguage(_ context.Context, text string) (string, error) {
	latin := 0
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Cyrillic, r):
			return "ru", nil
		case unicode.Is(unicode.Latin, r):
			latin++
		}
	}
	if latin > 0 {
		return "en", nil
	}
	return "", nil
}
