// SPDX-License-Identifier: Unlicense OR MIT

// Package langnames names the languages Telegram translates into, in the
// languages of the interface, and each in itself: "Немецкий", "German",
// "Deutsch". The names are the Unicode CLDR's, as golang.org/x/text keeps
// them, taken out by cmd/language-names for the languages of Targets in
// every language CLDR names them in, and kept here packed with zstd
// (names.zst, about 70 KB): the interface can take a new language with
// its names there already, and the client does not carry the whole of
// CLDR's tables of names, scripts and regions (2.2 MB).
//
// The file is read on the first name asked for; what stays in memory is
// the names of the languages asked in, not the file.
package langnames

//go:generate go run ../../../cmd/language-names

import (
	_ "embed"
	"errors"
	"strings"
	"sync"

	"komarugram/pkg/unpack"
)

// Targets are the languages Telegram translates into, as Telegram Desktop
// lists the server's (TranslationLanguagesList), without the variants of
// one language. cmd/language-names names these; a change here is followed
// by running it.
var Targets = []string{
	"af", "sq", "am", "ar", "hy", "az", "eu", "be", "bn", "bs", "bg", "ca",
	"ceb", "zh", "co", "hr", "cs", "da", "nl", "en", "eo", "et", "fi", "fr",
	"fy", "gl", "ka", "de", "el", "gu", "ht", "ha", "haw", "he", "hi", "hmn",
	"hu", "is", "ig", "id", "ga", "it", "ja", "jv", "kn", "kk", "km", "rw",
	"ko", "ku", "ky", "lo", "la", "lv", "lt", "lb", "mk", "mg", "ms", "ml",
	"mt", "mi", "mr", "mn", "my", "ne", "no", "ny", "or", "ps", "fa", "pl",
	"pt", "pa", "ro", "ru", "sm", "gd", "sr", "st", "sn", "sd", "si", "sk",
	"sl", "so", "es", "su", "sw", "sv", "tl", "tg", "ta", "tt", "te", "th",
	"tr", "tk", "uk", "ur", "ug", "uz", "vi", "cy", "xh", "yi", "yo", "zu",
}

// The file, unpacked, is lines of text:
//
//	komarugram-langnames 1
//	targets	af sq am …
//	self	Afrikaans␀shqip␀…
//	ru	африкаанс␀албанский␀…
//
// after the header, the codes the rows name, in their order; then the
// row of each language in itself, and a row for each language of CLDR
// that names them, its names in the order of the codes, separated by a
// zero byte. A name CLDR lacks is empty.
const (
	Header  = "komarugram-langnames 1"
	SelfRow = "self"
)

//go:embed names.zst
var packed []byte

var cache struct {
	mu    sync.Mutex
	codes map[string]int
	rows  map[string][]string // by locale; nil: no row for it
	err   error
}

// Name is the name of the language code in the language ui ("ru",
// "pt-BR"; its base is taken), the English name where that language has
// none, "" where neither has.
func Name(ui, code string) string {
	if name := lookup(base(ui), code); name != "" {
		return name
	}
	return lookup("en", code)
}

// Native is the name of the language code in itself, "" where CLDR has
// none.
func Native(code string) string {
	return lookup(SelfRow, code)
}

func base(tag string) string {
	tag = strings.ToLower(tag)
	if i := strings.IndexAny(tag, "-_"); i > 0 {
		tag = tag[:i]
	}
	return tag
}

func lookup(row, code string) string {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	names, known := cache.rows[row]
	if !known {
		names = load(row)
		if cache.rows == nil {
			cache.rows = map[string][]string{}
		}
		cache.rows[row] = names
	}
	i, ok := cache.codes[code]
	if !ok || i >= len(names) {
		return ""
	}
	return names[i]
}

// load unpacks the file and takes the row of locale out of it; the
// unpacked file is let go. The caller holds cache.mu.
func load(locale string) []string {
	if cache.err != nil {
		return nil
	}
	data, err := unpack.Zstd(packed)
	if err != nil {
		cache.err = err
		return nil
	}
	text := string(data)
	header, text, _ := strings.Cut(text, "\n")
	if header != Header {
		cache.err = errors.New("langnames: unknown file")
		return nil
	}
	targets, text, _ := strings.Cut(text, "\n")
	if cache.codes == nil {
		key, list, _ := strings.Cut(targets, "\t")
		if key != "targets" {
			cache.err = errors.New("langnames: no codes")
			return nil
		}
		cache.codes = map[string]int{}
		for i, code := range strings.Fields(list) {
			cache.codes[code] = i
		}
	}
	for line := range strings.SplitSeq(text, "\n") {
		key, names, ok := strings.Cut(line, "\t")
		if ok && key == locale {
			// A copy: the row keeps no part of the file alive.
			return strings.Split(strings.Clone(names), "\x00")
		}
	}
	return nil
}
