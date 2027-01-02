// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package asr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The module KOMARUGRAM_ASR names, the absolute path of a tinyasr.wasm, is of
// the version this package calls, and files that are no models are told of: the
// models themselves are large, and read by the live test of
// internal/messenger/speech.
func TestModule(t *testing.T) {
	path := os.Getenv("KOMARUGRAM_ASR")
	if path == "" {
		t.Skip("set KOMARUGRAM_ASR to a tinyasr.wasm")
	}
	if !Supported() {
		t.Skip("the sandbox does not compile here")
	}
	module, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := Files{Model: filepath.Join(dir, "model"), VAD: filepath.Join(dir, "vad")}
	for _, name := range []string{files.Model, files.VAD} {
		if err := os.WriteFile(name, []byte(strings.Repeat("not a model", 1000)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e, err := Open(t.Context(), module, files)
	if err == nil {
		e.Close()
		t.Fatal("a file that is no model was loaded")
	}
	if !strings.Contains(err.Error(), "the model does not load: ") {
		t.Fatalf("the module did not tell why: %v", err)
	}
	files.Model = filepath.Join(dir, "absent")
	if _, err := Open(t.Context(), module, files); !os.IsNotExist(err) {
		t.Fatalf("without a file: %v", err)
	}
}
