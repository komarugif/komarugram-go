// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"slices"

	"gio-mw/widget/radio"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/pkg/mediacodec"
	"komarugram/pkg/video"
)

// decoderSettings are the internal players: one FFmpeg, and for video
// stickers (WebM) and for GIFs and animated avatars (MP4) the choice between
// it and a WASM sandbox; for voice messages and music, the choice between
// the WASM sandboxes and the external player; and for videos, between the
// external player and the viewer, which plays them as MP4 animations play.
// Where the system has decoders, Android's codecs, they stand in FFmpeg's
// place, and M4A sound is offered them too.
type decoderSettings struct {
	program                            *programSetting
	stickers, animations, audio, video *decoderChoice
}

// decoderChoice is the player of one kind of media.
type decoderChoice struct {
	height heightTransition
	// title and hint are localization keys; hint may be empty.
	title, hint string
	// labels are the localization keys of the options that go by another
	// name here than in the other choices.
	labels  map[string]string
	program *programSetting
	// options are the values to choose from, "ffmpeg", or "system" where the
	// system has decoders, and "wasm" unless set,
	// and fallback the one that holds when none was chosen and FFmpeg's
	// presence does not decide: the last given, the client's own player,
	// as an empty setting plays.
	options  []string
	fallback string
	radios   *radio.Radios[string]
	chosen   func() string
	choose   func(string)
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
	audio := []string{"external", "wasm"}
	if mediacodec.Supported {
		audio = []string{"external", "wasm", "system"}
	}
	sounds := newDecoderChoice(program, "sticker_player.audio_title", systemText("sticker_player.audio_hint"), audio...)
	if mediacodec.Supported {
		// The system's codecs take over only the M4A: the sandbox plays the
		// rest either way.
		sounds.labels = map[string]string{"wasm": "sticker_player.audio_wasm", "system": "sticker_player.audio_system"}
	}
	return &decoderSettings{
		program:    program,
		stickers:   newStickerChoice(program, mediacodec.Supported),
		animations: newDecoderChoice(program, "sticker_player.mp4_title", "sticker_player.mp4_hint"),
		audio:      sounds,
		video:      newDecoderChoice(program, "sticker_player.video_title", systemText("sticker_player.video_hint"), "external", "internal"),
	}
}

// stickersAuto is the option for video stickers that stands for the setting
// left empty, where the system has decoders: stickersWASM tells what it plays
// with.
const stickersAuto = "auto"

// newStickerChoice is the choice for video stickers: with system, whether the
// system has decoders, it offers to leave it to the client.
func newStickerChoice(program *programSetting, system bool) *decoderChoice {
	if !system {
		return newDecoderChoice(program, "sticker_player.title", "")
	}
	c := newDecoderChoice(program, "sticker_player.title", "sticker_player.hint_system", stickersAuto, "wasm", "system")
	c.fallback = stickersAuto
	return c
}

// stickerSetting is what the settings keep for option of the video stickers.
func stickerSetting(option string) string {
	if option == stickersAuto {
		return ""
	}
	return option
}

// systemText is the key of the text that tells of the system's decoders in
// place of FFmpeg, where there are any.
func systemText(key string) string {
	if mediacodec.Supported {
		return key + "_system"
	}
	return key
}

// ownDecoder is the option in place of the sandbox: FFmpeg, or the system's
// decoders.
func ownDecoder() string {
	if mediacodec.Supported {
		return "system"
	}
	return "ffmpeg"
}

// newDecoderChoice is a choice among options, FFmpeg or the system's decoders
// and the WASM sandbox when none are given.
func newDecoderChoice(program *programSetting, title, hint string, options ...string) *decoderChoice {
	c := &decoderChoice{title: title, hint: hint, program: program, options: options}
	if len(options) == 0 {
		c.options = []string{ownDecoder(), "wasm"}
	} else {
		c.fallback = options[len(options)-1]
	}
	c.radios = radio.NewRadios(c.options, c.options[len(c.options)-1], func(value string) {
		if c.choose != nil {
			c.choose(value)
		}
	})
	return c
}

func (c *decoderChoice) current() string {
	if c.chosen != nil && slices.Contains(c.options, c.chosen()) {
		return c.chosen()
	}
	if c.fallback != "" {
		return c.fallback
	}
	if mediacodec.Supported {
		return "system"
	}
	if video.ResolveFFmpeg(c.program.custom()) != "" {
		return "ffmpeg"
	}
	return "wasm"
}

func (s *decoderSettings) Update(gtx layout.Context) {
	s.program.Update(gtx)
	for _, c := range []*decoderChoice{s.stickers, s.animations, s.audio, s.video} {
		c.radios.SetValue(c.current())
		c.radios.Update(gtx)
	}
}

func (c *decoderChoice) Layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	labels := make(map[string]string, len(c.options))
	for _, option := range c.options {
		if key := c.labels[option]; key != "" {
			labels[option] = l.T(key)
			continue
		}
		switch option {
		case "ffmpeg":
			labels[option] = "FFmpeg"
		default:
			switch option {
			case "external":
				labels[option] = playerText(l, "sticker_player.external")
			case "internal":
				labels[option] = l.T(systemText("sticker_player.internal"))
			default:
				labels[option] = l.T("sticker_player." + option)
			}
		}
	}
	hint := ""
	if c.hint != "" {
		hint = l.T(c.hint)
	}
	return settingsChoiceCard(gtx, &c.height, l.T(c.title), hint, func(gtx layout.Context) layout.Dimensions {
		return c.radios.Layout(gtx, radio.LeadingKind, labels)
	})
}
