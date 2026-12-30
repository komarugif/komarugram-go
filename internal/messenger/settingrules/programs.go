// SPDX-License-Identifier: Unlicense OR MIT

package settingrules

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/mediacodec"
	"komarugram/pkg/miniapp"
	"komarugram/pkg/player"
	"komarugram/pkg/video"
)

// PlayerFor picks the external player for media: the chosen one while it is
// installed, else the only player installed, else a fallback such as the
// browser of Mini Apps. ask is set when several players are installed and none of them
// is chosen; kind is "" when there is nothing to play in.
func PlayerFor(chosen player.Kind, installed []player.Kind) (kind player.Kind, ask bool) {
	for _, k := range installed {
		if k == chosen {
			return k, false
		}
	}
	players := DedicatedPlayers(installed)
	switch len(players) {
	case 0:
		// Only fallbacks, if anything.
		if len(installed) > 0 {
			return installed[0], false
		}
		return "", false
	case 1:
		return players[0], false
	}
	return "", true
}

// PlayerText is key's text, or where mpv does not run (Windows 7) its
// variant without mpv, key_no_mpv: it would be offered where it cannot be
// installed. Where players are apps (Android) it is key_app.
func PlayerText(l localization.Catalog, key string) string {
	if player.HandsOver {
		return l.T(key + "_app")
	}
	if !slices.Contains(player.Kinds, player.MPV) {
		return l.T(key + "_no_mpv")
	}
	return l.T(key)
}

// PlayerError is err as the user is told it: the reason a browser gives for a file
// it does not play is for developers.
func PlayerError(l localization.Catalog, err error) error {
	switch {
	case errors.Is(err, player.ErrCannotPlay):
		return errors.New(PlayerText(l, "player.browser_cannot_play"))
	case errors.Is(err, player.ErrNoApp):
		return errors.New(PlayerText(l, "player.none"))
	}
	return err
}

// PlayerTitle names a player in the settings: the browser one, stored as
// player.Chromium, plays in whatever browser Mini Apps run in, Firefox among
// them, so it is named after them.
func PlayerTitle(kind player.Kind, l localization.Catalog) string {
	if kind == player.System {
		return l.T("player.other_app")
	}
	if kind.Fallback() {
		return l.T("program.browser")
	}
	return kind.Title()
}

// DedicatedPlayers are the kinds that are players of their own, not a
// fallback.
func DedicatedPlayers(kinds []player.Kind) []player.Kind {
	var players []player.Kind
	for _, k := range kinds {
		if !k.Fallback() {
			players = append(players, k)
		}
	}
	return players
}

// StorageShort are the texts of what Mini Apps keep.
func StorageShort(l localization.Catalog) map[miniapp.Storage]string {
	return map[miniapp.Storage]string{
		miniapp.Ephemeral: l.T("settings.storage_none"), miniapp.PerApp: l.T("settings.storage_per_app"),
		miniapp.Shared: l.T("settings.storage_shared"),
	}
}

// PremiumLimit shows a limit's value: the upload limit in gigabytes as
// Telegram counts them, 1000 MiB each (4000 parts are "2 GB"), the others as
// they are.
func PremiumLimit(key string, value int, l localization.Catalog) string {
	if key != "upload_max_fileparts" {
		return strconv.Itoa(value)
	}
	gb := float64(value) * model.UploadPartSize / (1 << 20) / 1000
	number := strings.Replace(strconv.FormatFloat(math.Round(gb*10)/10, 'f', -1, 64), ".", l.T("number.decimal"), 1)
	return fmt.Sprintf(l.T("premium.gb"), number)
}

// Decoder is the choice of what plays one kind of media: the client's own
// players, with FFmpeg or in a sandbox, or the external one. Where the system
// has decoders, Android's codecs, they stand in FFmpeg's place, and M4A sound
// is offered them too.
type Decoder struct {
	// Title and Hint are texts; Hint may be empty.
	Title, Hint string
	// Options are the values to choose from, and Fallback the one that holds
	// when none was chosen; empty, FFmpeg's presence decides.
	Options  []string
	Fallback string
	// Labels are the texts of the options that go by another name here than in
	// the other choices.
	Labels map[string]string
}

// DecoderAuto is the option for video stickers that stands for the setting
// left empty, where the system has decoders.
const DecoderAuto = "auto"

// StickerDecoder is the choice for video stickers: with system, whether the
// system has decoders, it offers to leave it to the client.
func StickerDecoder(system bool) Decoder {
	if !system {
		return Decoder{Title: "sticker_player.title", Options: []string{ownDecoder(), "wasm"}}
	}
	return Decoder{Title: "sticker_player.title", Hint: "sticker_player.hint_system", Options: []string{DecoderAuto, "wasm", "system"}, Fallback: DecoderAuto}
}

// AnimationDecoder is the choice for GIFs and animated avatars.
func AnimationDecoder() Decoder {
	return Decoder{Title: "sticker_player.mp4_title", Hint: "sticker_player.mp4_hint", Options: []string{ownDecoder(), "wasm"}}
}

// AudioDecoder is the choice for voice messages and music.
func AudioDecoder() Decoder {
	d := Decoder{Title: "sticker_player.audio_title", Hint: systemText("sticker_player.audio_hint"), Options: []string{"external", "wasm"}, Fallback: "wasm"}
	if mediacodec.Supported {
		// The system's codecs take over only the M4A: the sandbox plays the
		// rest either way.
		d.Options, d.Fallback = append(d.Options, "system"), "system"
		d.Labels = map[string]string{"wasm": "sticker_player.audio_wasm", "system": "sticker_player.audio_system"}
	}
	return d
}

// VideoDecoder is the choice for videos: the external player, or the viewer,
// which plays them as animations play.
func VideoDecoder() Decoder {
	return Decoder{Title: "sticker_player.video_title", Hint: systemText("sticker_player.video_hint"), Options: []string{"external", "internal"}, Fallback: "internal"}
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

// Current is the option that holds: chosen, if it is one. ffmpeg is the
// program the user pointed at, "" for the one found.
func (d Decoder) Current(chosen, ffmpeg string) string {
	switch {
	case slices.Contains(d.Options, chosen):
		return chosen
	case d.Fallback != "":
		return d.Fallback
	case mediacodec.Supported:
		return "system"
	case video.ResolveFFmpeg(ffmpeg) != "":
		return "ffmpeg"
	}
	return "wasm"
}

// DecoderSetting is what the settings keep for option.
func DecoderSetting(option string) string {
	if option == DecoderAuto {
		return ""
	}
	return option
}

// Label names an option.
func (d Decoder) Label(l localization.Catalog, option string) string {
	if key := d.Labels[option]; key != "" {
		return l.T(key)
	}
	switch option {
	case "ffmpeg":
		return "FFmpeg"
	case "external":
		return PlayerText(l, "sticker_player.external")
	case "internal":
		return l.T(systemText("sticker_player.internal"))
	}
	return l.T("sticker_player." + option)
}

// ProgramErrorText says why a program was turned down.
func ProgramErrorText(err error, name string, l localization.Catalog) string {
	var version *player.VersionError
	switch {
	case errors.Is(err, video.ErrNotExecutable), errors.Is(err, player.ErrNotExecutable), errors.Is(err, miniapp.ErrNotExecutable):
		return l.T("program.not_executable")
	case errors.Is(err, video.ErrWrongProgram), errors.Is(err, player.ErrWrongProgram):
		return l.Format("program.wrong", map[string]string{"program": name})
	case errors.Is(err, miniapp.ErrNotBrowser):
		return l.T("program.not_browser")
	case errors.Is(err, miniapp.ErrOldFirefox):
		return l.T("program.old_firefox")
	case errors.Is(err, miniapp.ErrOldWebView):
		return l.T("program.old_webview")
	case errors.Is(err, player.ErrSnap):
		return l.T("program.snap")
	case errors.Is(err, player.ErrUnsupportedSystem):
		return l.T("program.unsupported_system")
	case errors.As(err, &version):
		return l.Format("program.old_version", map[string]string{"version": version.Version, "want": version.Want})
	}
	return l.T("program.failed") + ": " + ErrorText(err)
}
