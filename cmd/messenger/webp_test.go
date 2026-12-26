// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"bytes"
	"image"
	"os"
	"path/filepath"
	"testing"
)

// golang.org/x/image/webp registers itself when anything in the client
// imports it, a module of others included, and would then decode for all of
// it, in colours too pale (pkg/webp). It returns lossy pictures as YCbCr.
func TestNothingImportsTheOtherWebPDecoder(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "pkg", "webp", "testdata", "lossy.webp"))
	if err != nil {
		t.Fatal(err)
	}
	im, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := im.(*image.RGBA); !ok {
		t.Errorf("a lossy WebP is decoded to %T, not by komarugram/pkg/webp", im)
	}
}
