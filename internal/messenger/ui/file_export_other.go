// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js && !android

package ui

import "context"

// chooseExport and handOffExport are of where saves are staged (stagedSaves).
func chooseExport(context.Context, string) (string, error) { return "", errNoChooser }
func handOffExport(path string, err error) (string, error) { return path, err }
