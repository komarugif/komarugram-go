// SPDX-License-Identifier: Unlicense OR MIT

// Package emojis has the ordinary emoji of the pickers of both clients, the one
// with windows and the one in a terminal: by sections, as Telegram Desktop's are,
// and found by their names and keywords.
package emojis

import (
	"strings"
	"sync"

	"komarugram/internal/messenger/model"
)

// Count is how many sections there are.
const Count = len(sections)

// Titles are the texts of the catalog that name the sections.
var Titles = [Count]string{
	"composer.emoji_category1", "composer.emoji_category2", "composer.emoji_category3", "composer.emoji_category4",
	"composer.emoji_category5", "composer.emoji_category6", "composer.emoji_category7",
}

// Sections are the emoji of each.
var Sections = sync.OnceValue(func() (out [Count][]model.PickerItem) {
	for i, section := range sections {
		for _, e := range strings.Fields(section) {
			out[i] = append(out[i], model.PickerItem{ID: "emoji/" + e, Emoji: e})
		}
	}
	return out
})
