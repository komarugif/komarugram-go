// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"

	"gio-mw/widget/radio"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/settingrules"
	"komarugram/pkg/mediacodec"
	"komarugram/pkg/video"
)

// decoderSettings are the internal players: one FFmpeg, and for video
// stickers (WebM) and for GIFs and animated avatars (MP4) the choice between
// it and a WASM sandbox; for voice messages and music, the choice between
// the WASM sandboxes and the external player; and for videos, between the
// external player and the viewer, which plays them as MP4 animations play.
type decoderSettings struct {
	program                            *programSetting
	stickers, animations, audio, video *decoderChoice
}

// decoderChoice is the player of one kind of media.
type decoderChoice struct {
	settingrules.Decoder
	height  heightTransition
	program *programSetting
	radios  *radio.Radios[string]
	chosen  func() string
	choose  func(string)
}

func newDecoderSettings() *decoderSettings {
	program := &programSetting{
		title:  "FFmpeg",
		custom: func() string { return "" }, save: func(string) {},
		check: video.CheckFFmpeg,
		found: func(ctx context.Context) (string, string, error) {
			path := video.ResolveFFmpeg("")
			if path == "" {
				return "", "", nil
			}
			about, err := video.CheckFFmpeg(ctx, path)
			return path, about, err
		},
	}
	return &decoderSettings{
		program:    program,
		stickers:   newDecoderChoice(program, settingrules.StickerDecoder(mediacodec.Supported)),
		animations: newDecoderChoice(program, settingrules.AnimationDecoder()),
		audio:      newDecoderChoice(program, settingrules.AudioDecoder()),
		video:      newDecoderChoice(program, settingrules.VideoDecoder()),
	}
}

func newDecoderChoice(program *programSetting, d settingrules.Decoder) *decoderChoice {
	c := &decoderChoice{Decoder: d, program: program}
	c.radios = radio.NewRadios(c.Options, c.Options[len(c.Options)-1], func(value string) {
		if c.choose != nil {
			c.choose(value)
		}
	})
	return c
}

func (c *decoderChoice) current() string {
	chosen := ""
	if c.chosen != nil {
		chosen = c.chosen()
	}
	return c.Current(chosen, c.program.custom())
}

func (s *decoderSettings) Update(gtx layout.Context) {
	s.program.Update(gtx)
	for _, c := range []*decoderChoice{s.stickers, s.animations, s.audio, s.video} {
		c.radios.SetValue(c.current())
		c.radios.Update(gtx)
	}
}

func (c *decoderChoice) Layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	labels := make(map[string]string, len(c.Options))
	for _, option := range c.Options {
		labels[option] = c.Label(l, option)
	}
	hint := ""
	if c.Hint != "" {
		hint = l.T(c.Hint)
	}
	return settingsChoiceCard(gtx, &c.height, l.T(c.Title), hint, func(gtx layout.Context) layout.Dimensions {
		return c.radios.Layout(gtx, radio.LeadingKind, labels)
	})
}
