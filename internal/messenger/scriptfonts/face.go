// SPDX-License-Identifier: Unlicense OR MIT

package scriptfonts

import (
	"errors"
	"image"

	giofont "gioui.org/font"
	"gioui.org/font/opentype"
	"gioui.org/text"
	"github.com/go-text/typesetting/font"
)

// parse reads a font's file.
func parse(data []byte) (giofont.FontFace, error) {
	face, err := opentype.Parse(data)
	if err != nil {
		return giofont.FontFace{}, err
	}
	if face.Font().Typeface == "" {
		return giofont.FontFace{}, errors.New("the font has no family name")
	}
	return giofont.FontFace{Font: face.Font(), Face: face}, nil
}

// limited is a face that the shaper takes for the characters of runes only.
// A font of a script has Latin letters, digits and punctuation too, and
// one of the Han characters all the others have: without the limit, which
// of them draws a character would hang on the order of the fonts.
type limited struct{ font *font.Font }

// Face implements font.Face of Gio.
func (l limited) Face() *font.Face { return font.NewFace(l.font) }

func limit(f giofont.FontFace, runes Runes) giofont.FontFace {
	// The tables are shared, only the cmap is another.
	only := *f.Face.Face().Font
	only.Cmap = limitedCmap{Cmap: only.Cmap, runes: runes}
	return giofont.FontFace{Font: f.Font, Face: limited{&only}}
}

// limitedCmap lists the characters of runes alone, which is what the shaper
// chooses a face by, and still has the glyphs of the others: a run of a
// script is shaped with its spaces.
type limitedCmap struct {
	font.Cmap
	runes Runes
}

// RuneRanges implements font.CmapRuneRanger.
func (c limitedCmap) RuneRanges(dst [][2]rune) [][2]rune { return append(dst[:0], c.runes...) }

// Iter implements font.Cmap.
func (c limitedCmap) Iter() font.CmapIter { return &limitedIter{cmap: c} }

type limitedIter struct {
	cmap limitedCmap
	i    int
	off  rune
}

func (it *limitedIter) Next() bool { return it.i < len(it.cmap.runes) }

func (it *limitedIter) Char() (rune, font.GID) {
	span := it.cmap.runes[it.i]
	r := span[0] + it.off
	if it.off++; r == span[1] {
		it.i, it.off = it.i+1, 0
	}
	g, _ := it.cmap.Lookup(r)
	return r, g
}

// Watch returns images with the loader told of the text around them: the
// shaper shows its pictures of emoji every text it lays out, once, before
// it looks for fonts, and that is where the loader sees the characters.
// images may be nil.
func (l *Loader) Watch(images text.EmojiImages) text.EmojiImages {
	return watcher{images: images, loader: l}
}

type watcher struct {
	images text.EmojiImages
	loader *Loader
}

// Match implements text.EmojiImages.
func (w watcher) Match(text []rune) (id, length int) {
	if w.images != nil {
		if id, length = w.images.Match(text); length > 0 {
			return id, length
		}
	}
	w.loader.Note(text)
	return 0, 0
}

// Image implements text.EmojiImages.
func (w watcher) Image(id, size int) image.Image {
	if w.images == nil {
		return nil
	}
	return w.images.Image(id, size)
}
