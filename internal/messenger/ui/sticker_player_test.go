// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"testing"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/settingrules"
)

func TestDecoderChoicesLayout(t *testing.T) {
	for _, language := range []string{"ru", "en"} {
		t.Run(language, func(t *testing.T) {
			s := newDecoderSettings()
			for _, c := range []*decoderChoice{s.stickers, s.animations, s.audio} {
				t.Run(c.Title, func(t *testing.T) {
					h := &focusHarness{draw: func(gtx layout.Context) {
						c.radios.Update(gtx)
						c.Layout(gtx, localization.For(language))
					}}
					h.frame()
					h.frame()
				})
			}
		})
	}
}

// Where the system has decoders, a sticker plays in the sandbox unless they
// were chosen for it, or the sandbox would interpret its decoder; elsewhere
// the empty choice goes on to FFmpeg.
func TestStickersInSandbox(t *testing.T) {
	for _, c := range []struct {
		value                  string
		system, compiles, want bool
	}{
		{"", true, true, true},
		{"", true, false, false},
		{"", false, true, false},
		{"system", true, true, false},
		{"wasm", true, false, true},
		{"wasm", false, true, true},
		{"ffmpeg", false, true, false},
		{"ffmpeg", true, true, true}, // Not offered there: as empty.
	} {
		if got := stickersWASM(c.value, c.system, func() bool { return c.compiles }); got != c.want {
			t.Errorf("%+v: in the sandbox %v", c, got)
		}
	}
}

// Auto shows as chosen while the setting is empty, and choosing it empties
// the setting.
func TestStickerChoiceAuto(t *testing.T) {
	kept := ""
	c := newDecoderChoice(newDecoderSettings().program, settingrules.StickerDecoder(true))
	c.chosen = func() string { return kept }
	for _, option := range []string{"wasm", "system", settingrules.DecoderAuto} {
		kept = settingrules.DecoderSetting(option)
		if got := c.current(); got != option {
			t.Errorf("%q chosen and kept as %q shows as %q", option, kept, got)
		}
	}
	if kept != "" {
		t.Errorf("auto is kept as %q", kept)
	}
	for _, language := range []string{"ru", "en"} {
		h := &focusHarness{draw: func(gtx layout.Context) {
			c.radios.Update(gtx)
			c.Layout(gtx, localization.For(language))
		}}
		h.frame()
	}
	if own := newDecoderChoice(c.program, settingrules.StickerDecoder(false)); len(own.Options) != 2 {
		t.Errorf("without decoders of the system's the options are %v", own.Options)
	}
}
