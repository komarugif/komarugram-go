// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"komarugram/internal/messenger/langdetect"
	"komarugram/internal/messenger/langnames"
	"komarugram/internal/messenger/localization"
)

// translationTargets are the languages Telegram translates into
// (langnames.Targets).
var translationTargets = langnames.Targets

// isTranslationTarget tells whether Telegram translates into code.
func isTranslationTarget(code string) bool {
	return slices.Contains(translationTargets, code)
}

// languageName is a language's name in the language of the interface,
// "Английский", from its code; the code itself when there is no name, as
// for a language detected that Telegram does not translate into.
func languageName(l localization.Catalog, code string) string {
	return capitalized(languageInText(l, code))
}

// languageInText is a language's name as a sentence has it, in CLDR's
// own case: "английский", "English".
func languageInText(l localization.Catalog, code string) string {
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

// nativeLanguageName is a language's name in itself, "Deutsch".
func nativeLanguageName(code string) string {
	code = langdetect.Normalize(code)
	if name := langnames.Native(code); name != "" {
		return capitalized(name)
	}
	return code
}

func capitalized(name string) string {
	r, size := utf8.DecodeRuneInString(name)
	if size == 0 {
		return name
	}
	return string(unicode.ToTitle(r)) + name[size:]
}

// sortedLanguages are codes in the order of their names.
func sortedLanguages(l localization.Catalog, codes []string) []string {
	codes = slices.Clone(codes)
	slices.SortStableFunc(codes, func(a, b string) int {
		return strings.Compare(strings.ToLower(languageName(l, a)), strings.ToLower(languageName(l, b)))
	})
	return codes
}

// defaultTranslateTo is the language a translation goes into when the
// user chose none: the interface's, as Telegram Desktop's
// DefaultTranslateTo, English when the text is in it already, then
// Spanish.
func defaultTranslateTo(l localization.Catalog, from string) string {
	for _, code := range []string{string(l.Language()), "en", "es"} {
		if code != from && isTranslationTarget(code) {
			return code
		}
	}
	return "en"
}
