// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && cgo

package langdetect

import (
	"strings"
	"testing"
)

func TestNativeLanguages(t *testing.T) {
	t.Setenv("KOMARUGRAM_LANGID", "/nonexistent/langid.wasm")
	for _, tc := range []struct{ text, want string }{
		{"Мы договорились встретиться завтра утром у входа в парк.", "ru"},
		{"This afternoon we are going to the park with our friends.", "en"},
		{"123 😂!!!", ""},
		// The byte limit falls inside a Chinese character.
		{strings.Repeat("今天我们一起去公园散步，天气非常好。", 50), "zh"},
	} {
		got, err := Detect(t.Context(), tc.text)
		if err != nil || got != tc.want {
			t.Errorf("Detect(%.40q) = %q, %v, want %q", tc.text, got, err, tc.want)
		}
	}
}
