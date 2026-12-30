// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"os/exec"
	"strings"
	"testing"

	"komarugram/internal/testenv"
)

// With the tag nogio nothing of Gio is built: no package that only the windows
// need has come in by way of another, as the settings.
func TestBuildsWithoutGio(t *testing.T) {
	testenv.Integration(t, "lists the packages with the go command")
	out, err := exec.Command("go", "list", "-tags", "nogio", "-deps", "-f", "{{.ImportPath}} {{join .Imports \" \"}}", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		name, imports, _ := strings.Cut(line, " ")
		if strings.Contains(imports, "gioui.org/") || strings.HasPrefix(name, "gioui.org/") {
			t.Errorf("%s needs Gio", name)
		}
	}
}
