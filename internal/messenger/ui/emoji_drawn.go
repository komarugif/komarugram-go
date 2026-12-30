// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"runtime"

	"gio-mw/token"

	"gioui.org/font"
	"gioui.org/text"
	"golang.org/x/image/math/fixed"

	"komarugram/internal/messenger/emojis"
	"komarugram/internal/messenger/fonts"
	"komarugram/internal/messenger/model"
)

// emojiDrawn tells the emoji the fonts of the theme draw from those they
// do not, so that the picker offers only what is seen: an emoji newer than
// the fonts is a box, and a sequence they do not know falls apart into its
// parts. The answers are of one shaper, and are asked again of another: a
// theme made anew has the fonts of the settings as they are now.
type emojiDrawn struct {
	shaper   *text.Shaper
	typeface font.Typeface
	known    map[string]bool
	// seen are the answers of shows.
	seen map[string]bool
	// sections are the static sections without what is not drawn, asked up
	// to item at of section.
	sections    [emojis.Count][]model.PickerItem
	section, at int
	// slice is how many emoji of the sections are laid out to be asked in
	// one call of staticSections, 0 for all of them.
	slice int
}

// webEmojiSlice is slice in a browser. Without an emoji pack the emoji take
// it about half a millisecond each, and are two thousand: asked at once they
// held the page for most of a second as the picker first opened.
const webEmojiSlice = 16

// use makes d answer for the fonts of theme.
func (d *emojiDrawn) use(theme *token.Theme) {
	if theme == nil || d.shaper == theme.TextShaper {
		return
	}
	*d = emojiDrawn{shaper: theme.TextShaper, typeface: theme.Typescale[token.TypestyleBodyLarge].Font, known: map[string]bool{}, seen: map[string]bool{}}
	if runtime.GOOS == "js" {
		d.slice = webEmojiSlice
	}
}

// draws reports whether the fonts draw emoji as one glyph. Without a theme
// everything is taken for drawn.
func (d *emojiDrawn) draws(emoji string) bool {
	if d.shaper == nil || emoji == "" {
		return true
	}
	if fonts.Pictured(emoji) {
		return true
	}
	if drawn, ok := d.known[emoji]; ok {
		return drawn
	}
	drawn := d.layOut(emoji)
	d.known[emoji] = drawn
	return drawn
}

// layOut lays emoji out and reports whether it is one glyph.
func (d *emojiDrawn) layOut(emoji string) bool {
	d.shaper.LayoutString(text.Parameters{Font: font.Font{Typeface: d.typeface}, PxPerEm: fixed.I(16), MaxWidth: 1 << 20}, emoji)
	glyphs, drawn := 0, true
	for g, ok := d.shaper.NextGlyph(); ok; g, ok = d.shaper.NextGlyph() {
		// The glyphs that take no room are those of joiners and selectors,
		// and the one that ends the paragraph.
		if g.Advance <= 0 {
			continue
		}
		glyphs++
		if g.ID.Notdef() {
			drawn = false
		}
	}
	return drawn && glyphs == 1
}

// shows reports whether the fonts show something for emoji that a reader can
// take in: a picture, or the letters that a font without flags draws a flag
// as, and not the box of a character no font has. Without a theme everything
// is taken for shown.
func (d *emojiDrawn) shows(emoji string) bool {
	if d.shaper == nil || emoji == "" {
		return true
	}
	if fonts.Pictured(emoji) {
		return true
	}
	if shown, ok := d.seen[emoji]; ok {
		return shown
	}
	d.shaper.LayoutString(text.Parameters{Font: font.Font{Typeface: d.typeface}, PxPerEm: fixed.I(16), MaxWidth: 1 << 20}, emoji)
	glyphs, shown := 0, true
	for g, ok := d.shaper.NextGlyph(); ok; g, ok = d.shaper.NextGlyph() {
		if g.Advance <= 0 {
			continue
		}
		glyphs++
		if g.ID.Notdef() {
			shown = false
		}
	}
	shown = shown && glyphs > 0
	d.seen[emoji] = shown
	return shown
}

// filter returns the items without the emoji that are not drawn; stickers
// and custom emoji, which are pictures, stay. It returns items itself when
// all of them do.
func (d *emojiDrawn) filter(items []model.PickerItem) []model.PickerItem {
	if d.shaper == nil {
		return items
	}
	shown := func(item model.PickerItem) bool {
		return item.Media.Media != nil || d.draws(item.Emoji)
	}
	for i, item := range items {
		if shown(item) {
			continue
		}
		out := append([]model.PickerItem(nil), items[:i]...)
		for _, item := range items[i+1:] {
			if shown(item) {
				out = append(out, item)
			}
		}
		return out
	}
	return items
}

// staticSections are the emoji of the static sections that are drawn: of
// those asked so far, while asking.
func (d *emojiDrawn) staticSections() [emojis.Count][]model.PickerItem {
	all := emojis.Sections()
	if d.shaper == nil {
		return all
	}
	for laidOut := 0; d.asking(); d.section, d.at = d.section+1, 0 {
		items := all[d.section]
		for ; d.at < len(items); d.at++ {
			emoji := items[d.at].Emoji
			if _, known := d.known[emoji]; !known && !fonts.Pictured(emoji) {
				if d.slice > 0 && laidOut == d.slice {
					return d.sections
				}
				laidOut++
			}
			shown := d.sections[d.section]
			switch {
			case !d.draws(emoji):
			case len(shown) == d.at:
				// All so far are drawn: the section is a part of items,
				// not a copy.
				d.sections[d.section] = items[: d.at+1 : d.at+1]
			default:
				d.sections[d.section] = append(shown, items[d.at])
			}
		}
	}
	return d.sections
}

// asking reports whether staticSections has more to ask.
func (d *emojiDrawn) asking() bool { return d.shaper != nil && d.section < emojis.Count }

// askAll asks what staticSections has left at once.
func (d *emojiDrawn) askAll() {
	slice := d.slice
	d.slice = 0
	d.staticSections()
	d.slice = slice
}
