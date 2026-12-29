// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"strings"
	"unicode"
)

// AvatarColors are what is behind the letters of an avatar without a photo, as
// 0xRRGGBB: those of Telegram Desktop. Saved Messages have the one at
// SavedAvatarColor.
var AvatarColors = [...]uint32{0xE17076, 0xFAA774, 0xA695E7, 0x7BC862, 0x6EC9CB, 0x65AADD, 0xEE7AAE}

const SavedAvatarColor = 5

// AvatarColorIndex picks one for an id. Ids of groups and channels are
// negative, so the remainder is brought into range.
func AvatarColorIndex(id int64) int {
	n := int64(len(AvatarColors))
	return int((id%n + n) % n)
}

// Initials are up to two initial letters of a title.
func Initials(title string) string {
	var out []rune
	for _, word := range strings.Fields(title) {
		for _, r := range word {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				out = append(out, unicode.ToUpper(r))
				break
			}
		}
		if len(out) == 2 {
			break
		}
	}
	return string(out)
}
