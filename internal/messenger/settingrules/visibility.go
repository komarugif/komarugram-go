// SPDX-License-Identifier: Unlicense OR MIT

package settingrules

import (
	"komarugram/internal/messenger/preferences"
)

// GhostHidden are the boxes of what Ghost Mode hides, as AyuGram's Ghost
// Mode has them, an action of the account's to a box.
var GhostHidden = []string{"read", "online", "typing", "uploads", "recording", "stickers", "stories"}

// GhostKeeps are the Keep switches of g, in the order of GhostHidden.
func GhostKeeps(g *preferences.Ghost) []*bool {
	return []*bool{&g.KeepRead, &g.KeepOnline, &g.KeepTyping, &g.KeepUploads, &g.KeepRecording, &g.KeepStickers, &g.KeepStories}
}

// NotifySwitch is what the switch named by key turns on and off; its text
// is "notify." and the key.
func NotifySwitch(n *preferences.Notify, key string) *bool {
	switch key {
	case "desktop":
		return &n.Desktop
	case "sound":
		return &n.Sound
	case "name":
		return &n.Name
	case "text":
		return &n.Text
	case "private":
		return &n.Private
	case "groups":
		return &n.Groups
	case "channels":
		return &n.Channels
	case "all_accounts":
		return &n.AllAccounts
	case "background":
		return &n.Background
	}
	return new(bool)
}

// JournalDays are the days the journal is offered to be kept for.
var JournalDays = []int{1, 3, 7, 14, 30, 60, 90, 180, 365}
