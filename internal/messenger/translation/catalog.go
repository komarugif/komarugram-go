// SPDX-License-Identifier: Unlicense OR MIT

// Package translation keeps the models that translate on the device, and the
// translator (pkg/mt) while it is used: one for the whole process, whatever windows
// and accounts ask.
//
// A part of the model serves all languages, and each language has one of its own, so
// that any two that are there translate into each other. The user downloads the
// languages they want from the catalog built in, tinytranslate's own, pinned to a
// commit. No text leaves the device.
package translation

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"

	"komarugram/internal/messenger/modelstore"
)

//go:generate go run ../../../cmd/translation-models -o languages.json

//go:embed languages.json
var catalogJSON []byte

// Catalog are the languages there are, and what every one of them needs.
type Catalog struct {
	Core      modelstore.File
	Languages []Language
}

// Language is what a language has of its own: Words, its vocabulary, is needed to
// translate from it and into it, In from it, and Out into it.
type Language struct {
	Code           string
	Words, In, Out modelstore.File
}

// Pinned is how the catalog is written: sizes and hashes of files whose names and
// addresses follow from the codes.
type Pinned struct {
	// Base is the address of the directory of the files, at a commit.
	Base      string           `json:"base"`
	Core      Sum              `json:"core"`
	Languages []PinnedLanguage `json:"languages"`
}

// PinnedLanguage is a Language in Pinned.
type PinnedLanguage struct {
	Code  string `json:"code"`
	Words Sum    `json:"words"`
	In    Sum    `json:"in"`
	Out   Sum    `json:"out"`
}

// Sum is the size and the SHA-256 of a file, gzipped.
type Sum struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Names are the names of a language's files at the catalog's address, before their
// extension: of its words, and of what translates from it and into it.
func Names(code string) (words, in, out string) { return code, code + "_in", code + "_out" }

// CoreName is the name of the file all languages need, before its extension.
const CoreName = "core"

// Extension is the files', as they are kept; gzipped, ".gz" goes after it.
const Extension = ".ttpack"

// Builtin is the catalog built into the client.
var Builtin = sync.OnceValue(func() Catalog {
	var p Pinned
	if err := json.Unmarshal(catalogJSON, &p); err != nil {
		panic("translation: " + err.Error())
	}
	file := func(name string, s Sum) modelstore.File {
		return modelstore.File{Name: name + Extension, URL: strings.TrimSuffix(p.Base, "/") + "/" + name + Extension + ".gz", Size: s.Size, SHA256: s.SHA256}
	}
	c := Catalog{Core: file(CoreName, p.Core)}
	for _, l := range p.Languages {
		words, in, out := Names(l.Code)
		c.Languages = append(c.Languages, Language{Code: l.Code, Words: file(words, l.Words), In: file(in, l.In), Out: file(out, l.Out)})
	}
	return c
})

// Language returns the language of a code.
func (c Catalog) Language(code string) (Language, bool) {
	for _, l := range c.Languages {
		if l.Code == code {
			return l, true
		}
	}
	return Language{}, false
}

// packages are what is downloaded at once: a language, both ways.
func (c Catalog) packages() []modelstore.Package {
	var out []modelstore.Package
	for _, l := range c.Languages {
		out = append(out, modelstore.Package{ID: l.Code, Files: []modelstore.File{l.Words, l.In, l.Out}})
	}
	return out
}
