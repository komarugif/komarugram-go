// SPDX-License-Identifier: Unlicense OR MIT

package settingrules

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"komarugram/internal/messenger/langdetect"
	"komarugram/internal/messenger/langnames"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/preferences"
)

// TranslateSkip are the languages not translated: the user's, or the
// interface's.
func TranslateSkip(t preferences.Translation, l localization.Catalog) []string {
	if len(t.Skip) > 0 {
		return t.Skip
	}
	return []string{string(l.Language())}
}

// TranslationTargets are the languages Telegram translates into
// (langnames.Targets).
var TranslationTargets = langnames.Targets

// IsTranslationTarget tells whether Telegram translates into code.
func IsTranslationTarget(code string) bool {
	return slices.Contains(TranslationTargets, code)
}

// LanguageName is a language's name in the language of the interface,
// "Английский", from its code; the code itself when there is no name, as
// for a language detected that Telegram does not translate into.
func LanguageName(l localization.Catalog, code string) string {
	return Capitalized(LanguageInText(l, code))
}

// LanguageInText is a language's name as a sentence has it, in CLDR's
// own case: "английский", "English".
func LanguageInText(l localization.Catalog, code string) string {
	code = langdetect.Normalize(code)
	if code == "" {
		return ""
	}
	if name := langnames.Name(string(l.Language()), code); name != "" {
		return name
	}
	switch code {
	case "as", "ba", "yue":
		// Of the models on the device, and not of Telegram's languages.
		return l.T("speech.language_" + code)
	}
	return code
}

// NativeLanguageName is a language's name in itself, "Deutsch".
func NativeLanguageName(code string) string {
	code = langdetect.Normalize(code)
	if name := langnames.Native(code); name != "" {
		return Capitalized(name)
	}
	return code
}

// Capitalized is name with a capital first letter.
func Capitalized(name string) string {
	r, size := utf8.DecodeRuneInString(name)
	if size == 0 {
		return name
	}
	return string(unicode.ToTitle(r)) + name[size:]
}

// SortedLanguages are codes in the order of their names.
func SortedLanguages(l localization.Catalog, codes []string) []string {
	codes = slices.Clone(codes)
	slices.SortStableFunc(codes, func(a, b string) int {
		return strings.Compare(strings.ToLower(LanguageName(l, a)), strings.ToLower(LanguageName(l, b)))
	})
	return codes
}

// DefaultTranslateTo is the language a translation goes into when the
// user chose none: the interface's, as Telegram Desktop's
// DefaultTranslateTo, English when the text is in it already, then
// Spanish.
func DefaultTranslateTo(l localization.Catalog, from string) string {
	for _, code := range []string{string(l.Language()), "en", "es"} {
		if code != from && IsTranslationTarget(code) {
			return code
		}
	}
	return "en"
}
