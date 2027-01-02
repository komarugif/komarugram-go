// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package mt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The module KOMARUGRAM_MT names, the absolute path of a tinytranslate.wasm, is of
// the version this package calls, and a file that is no model is told of: the models
// themselves are large, and read by the live test of internal/messenger/translation.
func TestModule(t *testing.T) {
	path := os.Getenv("KOMARUGRAM_MT")
	if path == "" {
		t.Skip("set KOMARUGRAM_MT to a tinytranslate.wasm")
	}
	if !Supported() {
		t.Skip("the sandbox does not compile here")
	}
	module, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	core := filepath.Join(t.TempDir(), "core")
	if err := os.WriteFile(core, []byte(strings.Repeat("not a model", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if e, err := Open(t.Context(), module, core); err == nil {
		e.Close()
		t.Fatal("a file that is no model was loaded")
	} else if !strings.Contains(err.Error(), "the model does not load: ") {
		t.Fatalf("the module did not tell why: %v", err)
	}
	if _, err := Open(t.Context(), module, core+"-absent"); !os.IsNotExist(err) {
		t.Fatalf("without a file: %v", err)
	}
}
