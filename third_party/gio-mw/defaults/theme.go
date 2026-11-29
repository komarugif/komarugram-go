// SPDX-License-Identifier: Unlicense OR MIT

package defaults

import (
	"slices"

	"gio-mw/token"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/text"
)

// NewTheme constructs a Theme (and underlying text shaper).
// layout.Context is required to force initialization after the first frame.
func NewTheme(gtx layout.Context, scheme *token.Scheme) *token.Theme {
	if scheme == nil {
		panic("NewTheme: scheme is required")
	}

	isDarkTheme := token.IsDarkColorSet(scheme.Background)

	return &token.Theme{
		Scheme:     scheme,
		TextShaper: NewShaper(),
		Typescale:  NewTypescaleArray(Typefaces(), isDarkTheme),
		Widgets:    make(map[string]any),
	}
}

// NewShaper makes a text shaper of the fonts of the moment, as a theme's:
// the Go fonts, the program's own (SetFonts), the system's, and its emoji.
// Text shaped by two of them with the same fonts comes out the same.
func NewShaper() *text.Shaper {
	own := currentFonts()
	var shaperOptions []text.ShaperOption
	shaperOptions = append(shaperOptions, text.WithCollection(append(gofont.Collection(), own.Collection...)))
	if own.Emoji != "" {
		shaperOptions = append(shaperOptions, text.WithEmojiFamily(own.Emoji))
	}
	if own.EmojiImages != nil {
		shaperOptions = append(shaperOptions, text.WithEmojiImages(own.EmojiImages))
	}
	return text.NewShaper(shaperOptions...)
}

// Collection is the fonts a shaper made now loads before the system's, in
// its order: the Go fonts, then the program's own (SetFonts).
func Collection() []font.FontFace {
	return slices.Concat(gofont.Collection(), currentFonts().Collection)
}

// Typefaces are the typefaces of a theme made now: the program's own
// families (SetFonts) before those of the system, for text
// (TypefaceDefault) and for preformatted text (TypefacePreformatted).
func Typefaces() token.TypefaceArray {
	own := currentFonts()
	var typefaces token.TypefaceArray
	families := "Noto Sans, Liberation Sans, Noto Sans Arabic, Noto Sans Hebrew, Noto Color Emoji, sans-serif"
	if own.Emoji != "" {
		// The shaper draws emoji with the font of the program's own. Named
		// here, a font of this family would draw the digits of all text
		// on a system without the text fonts named before it: the families
		// named are tried before what stands in for sans-serif.
		families = "Noto Sans, Liberation Sans, Noto Sans Arabic, Noto Sans Hebrew, sans-serif"
	}
	typefaces[token.TypefaceDefault] = withFamilies(own.Default, families)
	typefaces[token.TypefacePreformatted] = withFamilies(own.Preformatted, "Noto Sans Mono, Liberation Mono, monospace")
	return typefaces
}
