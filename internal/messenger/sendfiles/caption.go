// SPDX-License-Identifier: Unlicense OR MIT

package sendfiles

import (
	"unicode/utf16"

	"komarugram/internal/messenger/model"
)

// CaptionLimit is how long a caption may be for the account of store: more with
// Premium.
func CaptionLimit(store any) int {
	if source, ok := store.(model.PremiumSource); ok {
		if limit := source.Premium().Limit("caption_length_limit"); limit > 0 {
			return limit
		}
	}
	return 1024
}

// CaptionLength is a text's length as Telegram counts it.
func CaptionLength(text string) int { return len(utf16.Encode([]rune(text))) }
