// SPDX-License-Identifier: Unlicense OR MIT

// Package speech keeps the models that recognize speech on the device, and the
// recognizer (pkg/asr) while it is used: one for the whole process, whatever
// windows and accounts ask, as a model takes over 100 MB of memory.
//
// A model knows a few languages. The user downloads those they want from the
// catalog built in, Telegram's own models on Hugging Face pinned to a commit,
// and chooses one. Nothing is downloaded until they do, and no sound leaves the
// device.
package speech

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"

	"komarugram/internal/messenger/modelstore"
)

//go:generate go run ../../../cmd/speech-models -o models.json

//go:embed models.json
var catalogJSON []byte

// Catalog are the models there are, and what every one of them needs.
type Catalog struct {
	// VAD finds the speech in a sound, Paragraphs parts a long text, and
	// Languages tells which language is spoken.
	VAD, Paragraphs, Languages File
	Models                     []Model
}

// File is a file of the catalog, and State what there is of a model on the disk.
type (
	File  = modelstore.File
	State = modelstore.State
)

// Model is a model of the catalog.
type Model struct {
	ID string
	// Languages are their codes, as "en" or "uz-Cyrl", the more used first.
	Languages []string
	File      File
}

// Builtin is the catalog built into the client.
var Builtin = sync.OnceValue(func() Catalog {
	var c Catalog
	if err := json.Unmarshal(catalogJSON, &c); err != nil {
		panic("speech: " + err.Error())
	}
	return c
})

// helpers are the files every model needs.
func (c Catalog) helpers() []File { return []File{c.VAD, c.Paragraphs, c.Languages} }

func (c Catalog) packages() []modelstore.Package {
	var out []modelstore.Package
	for _, m := range c.Models {
		out = append(out, modelstore.Package{ID: m.ID, Files: []File{m.File}})
	}
	return out
}

// Model returns the model of an ID.
func (c Catalog) Model(id string) (Model, bool) {
	for _, m := range c.Models {
		if m.ID == id {
			return m, true
		}
	}
	return Model{}, false
}

// Base is the language of a code without its script or its region: "uz" of
// "uz-Cyrl".
func Base(code string) string {
	base, _, _ := strings.Cut(code, "-")
	return base
}

// Spoken are the codes of m that sound apart, one for each language: the scripts
// and the regions of one are not told by ear.
func (m Model) Spoken() []string {
	var out []string
	seen := map[string]bool{}
	for _, code := range m.Languages {
		if base := Base(code); !seen[base] {
			seen[base] = true
			out = append(out, code)
		}
	}
	return out
}

// Has reports whether m recognizes the language of a code, whatever its script.
func (m Model) Has(code string) bool {
	for _, c := range m.Languages {
		if strings.EqualFold(Base(c), Base(strings.ReplaceAll(code, "_", "-"))) {
			return true
		}
	}
	return false
}
