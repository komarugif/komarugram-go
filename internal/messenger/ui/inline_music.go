// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"regexp"
	"strings"
)

// musicLinkBot is asked inline, without the user naming it, when the field
// holds a single track link of Spotify or SoundCloud: its panel opens over
// the field as if "@komarusavebot <link>" were typed, and a click sends the
// track. The bot is the komarusavebot project's own.
const musicLinkBot = "komarusavebot"

// The patterns mirror the bot's own parsing of links: Spotify's
// ParseTrackLink and SoundCloud's, of the komarusavebot project.
var (
	spotifyTrackLink = regexp.MustCompile(`(?i)^(?:https?://)?open\.spotify\.com/(?:intl-[a-z-]+/)?track/[A-Za-z0-9]{22}(?:\?\S*)?$|^spotify:track:[A-Za-z0-9]{22}$`)
	soundcloudLink   = regexp.MustCompile(`(?i)^https?://(?:www\.|m\.)?soundcloud\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/?(?:\?\S*)?$`)
)

// parseMusicLink returns the link the whole text of the field is, a track
// link of Spotify or SoundCloud, and "" for anything else. A link with text
// around it is not a query: the user is writing a message, not asking a bot.
func parseMusicLink(text string) string {
	text = strings.TrimSpace(text)
	if text != "" && (spotifyTrackLink.MatchString(text) || soundcloudLink.MatchString(text)) {
		return text
	}
	return ""
}
