// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"math"
	"sort"
)

// Tokens are a bubble's button and message text tokens (widget-sandbox's
// docs/sdk-v1.md §2.4), which the renderer sets as variables on the
// widget's root and checks the grammar of: a token left empty, or one it
// refuses, keeps the reference value.
type Tokens struct {
	// Button are the button's: bg, text, radius, font, padding, height,
	// pressedOpacity, disabledOpacity, as CSS values.
	Button map[string]string
	// FontSize is the message text's size in CSS px (8–64), LineHeight
	// unitless (1–3), TextPadding one to four CSS lengths: the body's margin.
	FontSize, LineHeight float64
	TextPadding          string
}

// buttonTokens are the keys of the button's tokens.
var buttonTokens = map[string]bool{"bg": true, "text": true, "radius": true, "font": true, "padding": true, "height": true, "pressedOpacity": true, "disabledOpacity": true}

// maxToken bounds a token's value; the renderer checks what it is.
const maxToken = 128

// json is the tokens as the theme message carries them.
func (t Tokens) json() (button, text value) {
	button, text = object(), object()
	keys := make([]string, 0, len(t.Button))
	for k := range t.Button {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := t.Button[k]; buttonTokens[k] && v != "" && len(v) <= maxToken {
			button.set(k, str(v))
		}
	}
	finite := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
	if finite(t.FontSize) && t.FontSize >= 8 && t.FontSize <= 64 {
		text.set("fontSize", num(t.FontSize))
	}
	if finite(t.LineHeight) && t.LineHeight >= 1 && t.LineHeight <= 3 {
		text.set("lineHeight", num(t.LineHeight))
	}
	if v := t.TextPadding; v != "" && len(v) <= maxToken {
		text.set("padding", str(v))
	}
	return button, text
}
