// SPDX-License-Identifier: Unlicense OR MIT

package settingrules

import (
	"slices"
	"strings"
	"unicode"
)

// The panels of commands of both clients find a function, an account or a
// setting by what is written, alike.

// folded is text as it is compared: "ё" is written as "е" too, and so is "э",
// as in "кэш".
func folded(text string) string {
	return strings.Map(func(r rune) rune {
		if r = unicode.ToLower(r); r == 'ё' || r == 'э' {
			return 'е'
		}
		return r
	}, text)
}

// Matching are those of all that have every word of query, in any order: text is
// what one is called, and about what else it is found by, as the page it is on.
// Those that say it themselves are before those whose page does. Without a query
// it is all of them.
func Matching[T any](all []T, query string, of func(T) (text, about string)) []T {
	query = strings.Join(strings.Fields(folded(query)), " ")
	if query == "" {
		return all
	}
	words := strings.Fields(query)
	has := func(in string) bool {
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(in, w) })
	}
	const ranks = 7
	var found [ranks][]T
	for _, one := range all {
		text, about := of(one)
		if text = folded(text); !has(text + " " + folded(about)) {
			continue
		}
		rank := ranks - 1
		switch {
		case text == query:
			rank = 0
		case strings.HasPrefix(text, query):
			rank = 1
		case strings.Contains(" "+text, " "+query):
			rank = 2
		case strings.Contains(text, query):
			rank = 3
		case has(text):
			rank = 4
		case slices.ContainsFunc(words, func(w string) bool { return strings.Contains(text, w) }):
			rank = 5
		}
		found[rank] = append(found[rank], one)
	}
	return slices.Concat(found[:]...)
}
