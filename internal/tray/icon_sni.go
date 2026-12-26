// SPDX-License-Identifier: Unlicense OR MIT

//go:build (linux && !android) || freebsd

package tray

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"komarugram/assets"
)

// symbolName is the icon the panel is told of, a file of the directory it is
// told of too.
const symbolName = "komarugram-go-tray-symbolic"

// themed is the monochrome icon for a panel that colors it as its own text:
// its name and its directory, both "" for the panels not known to. Plasma does
// (checked on 6.8); elsewhere the lines, white as they are, would be lost on a
// light panel, and the icon in color is seen on any.
func themed() (name, dir string) {
	if !slices.Contains(strings.Split(os.Getenv("XDG_CURRENT_DESKTOP"), ":"), "KDE") {
		return "", ""
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", ""
	}
	dir = filepath.Join(cache, "komarugram-go", "tray")
	if err := writeSymbol(dir); err != nil {
		log.Printf("tray: %v", err)
		return "", ""
	}
	return symbolName, dir
}

// writeSymbol puts the icon into dir, unless it is there.
func writeSymbol(dir string) error {
	path := filepath.Join(dir, symbolName+".svg")
	svg := symbol()
	if is, err := os.ReadFile(path); err == nil && bytes.Equal(is, svg) {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, svg, 0o600)
}

// symbol is tray_monochrome.svg in the color KDE gives its class
// ColorScheme-Text, by a style it finds by its id.
func symbol() []byte {
	svg := string(assets.TrayMonochrome)
	for _, attr := range []string{"fill", "stroke"} {
		svg = strings.ReplaceAll(svg, attr+`="#ffffff"`, `class="ColorScheme-Text" `+attr+`="currentColor"`)
	}
	end := strings.Index(svg, ">") + 1
	return []byte(svg[:end] + `<style type="text/css" id="current-color-scheme">.ColorScheme-Text { color: #232629; }</style>` + svg[end:])
}
