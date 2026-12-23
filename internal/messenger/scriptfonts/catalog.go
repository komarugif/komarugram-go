// SPDX-License-Identifier: Unlicense OR MIT

// Package scriptfonts gives the client the fonts of the scripts its own
// lack, where the system has none to fall back on: in a browser. It learns
// from the text laid out which characters have no glyph, fetches the font of
// their script the first time one is met, and keeps it in the cache
// directory. A font no text needs is never fetched.
//
// The fonts are Noto's, at pinned commits of its repositories. index.json,
// made by cmd/script-fonts, has their addresses, sizes and hashes, and the
// characters each is asked for, so that what no font has asks for nothing.
package scriptfonts

import (
	_ "embed" // the catalog
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"sync"
	"unicode/utf8"
)

// Font is a font of the catalog.
type Font struct {
	// ID names the font's file in the cache directory and in the record of
	// the fonts used.
	ID string `json:"id"`
	// Family is the font's family.
	Family string `json:"family"`
	// Lang is the language whose shapes of the unified Han characters the
	// font has, "" for a font without them: zh-Hans, zh-Hant, ja or ko.
	Lang   string `json:"lang,omitempty"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	// Runes are the characters the font draws, less those the client's own
	// fonts have.
	Runes Runes `json:"runes"`
}

// Runes is a set of characters: ranges, both ends included, in order and
// apart from one another. In JSON it is the varints of each range's gap from
// the one before and of its length less one, in base64.
type Runes [][2]rune

// Contains reports whether r is in the set.
func (s Runes) Contains(r rune) bool {
	i := sort.Search(len(s), func(i int) bool { return s[i][1] >= r })
	return i < len(s) && s[i][0] <= r
}

// Without returns the characters of s that are not in t.
func (s Runes) Without(t Runes) Runes {
	var out Runes
	for _, r := range s {
		from := r[0]
		i := sort.Search(len(t), func(i int) bool { return t[i][1] >= from })
		for ; i < len(t) && t[i][0] <= r[1]; i++ {
			if t[i][0] > from {
				out = append(out, [2]rune{from, t[i][0] - 1})
			}
			from = t[i][1] + 1
		}
		if from <= r[1] {
			out = append(out, [2]rune{from, r[1]})
		}
	}
	return out
}

// MarshalJSON implements json.Marshaler.
func (s Runes) MarshalJSON() ([]byte, error) {
	var b []byte
	next := rune(0)
	for _, r := range s {
		b = binary.AppendUvarint(b, uint64(r[0]-next))
		b = binary.AppendUvarint(b, uint64(r[1]-r[0]))
		next = r[1] + 1
	}
	return json.Marshal(b)
}

// UnmarshalJSON implements json.Unmarshaler.
func (s *Runes) UnmarshalJSON(data []byte) error {
	var b []byte
	if err := json.Unmarshal(data, &b); err != nil {
		return err
	}
	*s = nil
	next := uint64(0)
	for len(b) > 0 {
		gap, n := binary.Uvarint(b)
		if n <= 0 {
			return errors.New("scriptfonts: bad ranges")
		}
		length, m := binary.Uvarint(b[n:])
		if m <= 0 || gap > utf8.MaxRune || length > utf8.MaxRune || next+gap+length > utf8.MaxRune {
			return errors.New("scriptfonts: bad ranges")
		}
		b = b[n+m:]
		*s = append(*s, [2]rune{rune(next + gap), rune(next + gap + length)})
		next += gap + length + 1
	}
	return nil
}

// index.json is made by cmd/script-fonts.
//
//go:embed index.json
var index []byte

// Index is the form of index.json.
type Index struct {
	Fonts []Font `json:"fonts"`
}

// Catalog returns the fonts, those asked first before the others: a small
// font of one script before the symbols, and these before the large ones of
// the Han characters.
var Catalog = sync.OnceValue(func() []Font {
	var i Index
	if err := json.Unmarshal(index, &i); err != nil {
		panic("scriptfonts: " + err.Error())
	}
	return slices.Clip(i.Fonts)
})
