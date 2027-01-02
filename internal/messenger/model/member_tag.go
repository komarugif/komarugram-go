// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-text/typesetting/segmenter"
)

const MemberTagLimit = 16

// CanEditTag uses the actual membership, independently of any pending
// permission edits on the group's management page.
func (c ChannelManage) CanEditTag(a ChannelPerson) bool {
	if !c.Group() || !a.Member || a.Banned || a.Chat.Kind != KindUser || a.Chat.ID == 0 {
		return false
	}
	if a.Self {
		return c.Creator || c.Admin || !c.TagBlocked && a.Restrictions.Flags&RestrictRank == 0 && (c.Unrestricted || c.Restrictions.Flags&RestrictRank == 0)
	}
	return c.Can(AdminRanks) && c.Editable(a)
}

// FilterMemberTag strips whole emoji sequences, including joined families
// and keycaps. Keep spaces while the user is still typing.
func FilterMemberTag(text string) string {
	var seg segmenter.Segmenter
	seg.Init([]rune(text))
	it := seg.GraphemeIterator()
	var out strings.Builder
	length := 0
	for it.Next() {
		g := it.Grapheme().Text
		if IsEmoji(string(g)) {
			continue
		}
		if length+len(g) > MemberTagLimit {
			break
		}
		for _, r := range g {
			if !unicode.IsControl(r) {
				out.WriteRune(r)
				length++
			}
		}
	}
	return out.String()
}

// IsEmoji reports whether the grapheme g is an emoji: a pictograph, a
// flag, a keycap, or a character asked to show as emoji (U+FE0F). Symbols
// that are emoji only on request, such as © or a digit, are text without it.
func IsEmoji(g string) bool {
	if strings.ContainsRune(g, 0xFE0F) || strings.ContainsRune(g, 0x20E3) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(g)
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF: // pictographs, flags, emoticons
		return true
	case r >= 0x2600 && r <= 0x27BF: // ☀ ❤ ✅ and the like
		return true
	case r >= 0x2300 && r <= 0x23FF: // ⌚ ⏰ ⏳
		return true
	case r >= 0x2B00 && r <= 0x2BFF: // ⬛ ⭐
		return true
	case r == 0x3030 || r == 0x303D || r == 0x3297 || r == 0x3299:
		return true
	}
	return false
}
