// SPDX-License-Identifier: Unlicense OR MIT

package scriptfonts

import (
	"slices"
	"strings"
	"unicode"
)

// hanLang returns the shapes of the Han characters a reader of a language
// expects, as Font.Lang names them: "ja" of "ja-JP", "zh-Hant" of "zh-TW";
// "" for a language written without them.
func hanLang(tag string) string {
	parts := strings.Split(strings.ToLower(strings.ReplaceAll(tag, "_", "-")), "-")
	switch parts[0] {
	case "ja", "ko":
		return parts[0]
	case "zh", "yue":
		for _, p := range parts[1:] {
			switch p {
			case "hant", "tw", "hk", "mo":
				return "zh-Hant"
			case "hans", "cn", "sg":
				return "zh-Hans"
			}
		}
		if parts[0] == "yue" {
			return "zh-Hant"
		}
		return "zh-Hans"
	}
	return ""
}

// textLang guesses the language of a text with Han characters by the
// letters only one language has beside them: the kana are Japanese, the
// hangul Korean. "" when there are none.
func textLang(text []rune) string {
	for _, r := range text {
		switch {
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			return "ja"
		case unicode.Is(unicode.Hangul, r):
			return "ko"
		}
	}
	return ""
}

// preferred returns the fonts of the user's languages, the first language's
// first. The same character has another shape in each language: which font
// draws it is the reader's language to choose, as browsers have it.
func preferred(fonts []Font, languages []string) []int {
	var out []int
	for _, tag := range languages {
		lang := hanLang(tag)
		if lang == "" {
			continue
		}
		if i := byLang(fonts, lang); i >= 0 && !slices.Contains(out, i) {
			out = append(out, i)
		}
	}
	return out
}

func byLang(fonts []Font, lang string) int {
	return slices.IndexFunc(fonts, func(f Font) bool { return f.Lang == lang })
}

// pick returns the font to draw r with, -1 for none. usable tells the fonts
// that may be fetched, held those here or on their way: one of them is
// taken before another is fetched, unless a font the user's languages
// prefer has r. text is r and what follows it.
func pick(fonts []Font, preferred []int, r rune, text []rune, usable, held func(int) bool) int {
	has := func(i int) bool { return usable(i) && fonts[i].Runes.Contains(r) }
	for _, i := range preferred {
		// The other characters these fonts have, as ★, are not a reason to
		// fetch one.
		if (held(i) || unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Bopomofo)) && has(i) {
			return i
		}
	}
	for i := range fonts {
		if held(i) && has(i) {
			return i
		}
	}
	for i, f := range fonts {
		if f.Lang == "" && has(i) {
			return i
		}
	}
	// Punctuation of these scripts, as 「, of the preferred font too.
	for _, i := range preferred {
		if has(i) {
			return i
		}
	}
	if lang := textLang(text); lang != "" {
		if i := byLang(fonts, lang); i >= 0 && has(i) {
			return i
		}
	}
	for i := range fonts {
		if has(i) {
			return i
		}
	}
	return -1
}
