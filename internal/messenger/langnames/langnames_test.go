// SPDX-License-Identifier: Unlicense OR MIT

package langnames

import (
	"slices"
	"strings"
	"testing"

	"komarugram/pkg/unpack"
)

func TestNames(t *testing.T) {
	for _, c := range []struct{ ui, code, want string }{
		{"ru", "de", "немецкий"},
		{"en", "de", "German"},
		{"pt-BR", "en", "inglês"},
		{"de", "ja", "Japanisch"},
		// No row for the language: English.
		{"tlh", "fr", "French"},
		{"ru", "xx", ""},
	} {
		if got := Name(c.ui, c.code); got != c.want {
			t.Errorf("Name(%q, %q) = %q, want %q", c.ui, c.code, got, c.want)
		}
	}
	if got := Native("de"); got != "Deutsch" {
		t.Errorf("Native(de) = %q", got)
	}
}

// The file names the codes of Targets, in their order: a change of
// Targets without cmd/language-names fails here.
func TestFileNamesTargets(t *testing.T) {
	data, err := unpack.Zstd(packed)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	if lines[0] != Header {
		t.Fatalf("header %q", lines[0])
	}
	codes := strings.Fields(strings.TrimPrefix(lines[1], "targets\t"))
	if !slices.Equal(codes, Targets) {
		t.Fatal("names.zst is of other codes: run go run ./cmd/language-names")
	}
	for _, code := range Targets {
		if Name("en", code) == "" {
			t.Errorf("no English name of %q", code)
		}
	}
}
