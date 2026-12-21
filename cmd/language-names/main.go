// SPDX-License-Identifier: Unlicense OR MIT

// Command language-names writes the names of the languages Telegram
// translates into, internal/messenger/langnames/names.zst:
//
//	go run ./cmd/language-names
//
// (or go generate ./internal/messenger/langnames). It names the codes of
// langnames.Targets in every language CLDR names them in, each language
// in itself too, from the tables of golang.org/x/text/language/display,
// and packs them with zstd: the client reads the file, not x/text's
// tables, which are not linked into it. Run it after a change of
// langnames.Targets or of x/text's version.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"

	"github.com/klauspost/compress/zstd"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	"komarugram/internal/messenger/langnames"
)

func main() {
	out := flag.String("o", defaultOut(), "the file to write")
	flag.Parse()
	data, rows := build()
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBestCompression), zstd.WithEncoderConcurrency(1))
	if err != nil {
		log.Fatal(err)
	}
	packed := enc.EncodeAll(data, nil)
	if err := os.WriteFile(*out, packed, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s: %d languages in %d, %d bytes, %d unpacked\n", *out, len(langnames.Targets), rows, len(packed), len(data))
}

// defaultOut is the package's file: from the package's directory, as go
// generate runs it, or from the repository's root.
func defaultOut() string {
	if _, err := os.Stat("langnames.go"); err == nil {
		return "names.zst"
	}
	return "internal/messenger/langnames/names.zst"
}

// build makes the file's text, and tells how many languages name the
// codes. A language of CLDR is taken by its base alone: its regional
// variants differ in a few names, and the interface is in languages.
func build() ([]byte, int) {
	var b bytes.Buffer
	b.WriteString(langnames.Header + "\n")
	b.WriteString("targets\t" + strings.Join(langnames.Targets, " ") + "\n")
	row := func(key string, name func(any) string) bool {
		names := make([]string, len(langnames.Targets))
		any := false
		for i, code := range langnames.Targets {
			names[i] = name(language.Make(code))
			if strings.ContainsAny(names[i], "\x00\n\t") {
				log.Fatalf("%s names %s with a separator: %q", key, code, names[i])
			}
			any = any || names[i] != ""
		}
		if !any {
			return false
		}
		b.WriteString(key + "\t" + strings.Join(names, "\x00") + "\n")
		return true
	}
	row(langnames.SelfRow, display.Self.Name)
	var locales []string
	for _, tag := range display.Supported.Tags() {
		if s := tag.String(); !strings.Contains(s, "-") {
			locales = append(locales, s)
		}
	}
	slices.Sort(locales)
	rows := 0
	for _, locale := range locales {
		if row(locale, display.Tags(language.Make(locale)).Name) {
			rows++
		}
	}
	return b.Bytes(), rows
}
