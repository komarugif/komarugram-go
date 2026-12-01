// SPDX-License-Identifier: Unlicense OR MIT

//go:build ignore

// Update takes Telegram's bundles from a checkout of widget-sandbox, as they
// are, and writes them here zstd-compressed, the way the program embeds its
// modules (pkg/unpack): the frame tells its size.
//
//	go run ./pkg/widget/bundles/update.go <widget-sandbox>/packages/desktop/WidgetJS
//
// The renderer's bundle is for WebView renderers and is not taken.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/klauspost/compress/zstd"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./pkg/widget/bundles/update.go <widget-sandbox>/packages/desktop/WidgetJS")
		os.Exit(2)
	}
	_, self, _, _ := runtime.Caller(0)
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBestCompression), zstd.WithEncoderConcurrency(1))
	if err != nil {
		fail(err)
	}
	for _, name := range []string{"sandbox-bundle.js", "sandbox-bundle.qbc", "validator-bundle.js", "validator-bundle.qbc"} {
		data, err := os.ReadFile(filepath.Join(os.Args[1], name))
		if err != nil {
			fail(err)
		}
		out := filepath.Join(filepath.Dir(self), name+".zst")
		if err := os.WriteFile(out, enc.EncodeAll(data, nil), 0o644); err != nil {
			fail(err)
		}
		fmt.Println("wrote", out)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
