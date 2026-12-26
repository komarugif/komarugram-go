// SPDX-License-Identifier: Unlicense OR MIT

package fonts

import (
	"log"
	"slices"

	giofont "gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/text"
	"github.com/go-text/typesetting/font"
)

// scripts fetches the fonts of the scripts that no other font has, as the
// text needs them (scriptfonts.Loader); nil where the system has fonts, as
// everywhere but in a browser. Apply is what uses it, with applyMu held.
var scripts scriptLoader

func init() { scripts = newScripts() }

// scriptLoader is what of scriptfonts.Loader is used here: the others'
// builds do without its catalog.
type scriptLoader interface {
	Preload()
	Configure(covered func(rune) bool, languages []string)
	Key() string
	Faces() []giofont.FontFace
	Watch(text.EmojiImages) text.EmojiImages
}

// scriptsLoaded tells that Preload was called.
var scriptsLoaded bool

// scriptsKey is scripts' part of appliedKey.
func scriptsKey() string {
	if scripts == nil {
		return ""
	}
	if !scriptsLoaded {
		scriptsLoaded = true
		scripts.Preload()
	}
	return scripts.Key()
}

// coverage tells the characters that the fonts of the client, or own,
// those of the user, have.
func coverage(own []giofont.FontFace) func(rune) bool {
	var cmaps []font.Cmap
	for _, f := range slices.Concat(gofont.Collection(), own) {
		cmaps = append(cmaps, f.Face.Face().Cmap)
	}
	return func(r rune) bool {
		for _, c := range cmaps {
			if _, ok := c.Lookup(r); ok {
				return true
			}
		}
		return false
	}
}

// scriptsChanged gives the themes the fonts scripts got.
func scriptsChanged() {
	applyMu.Lock()
	defer applyMu.Unlock()
	if err := apply(last.files, last.packs); err != nil {
		log.Printf("fonts: %v", err)
	}
}
