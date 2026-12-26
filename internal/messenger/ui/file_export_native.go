// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package ui

func openLocalFile(path, _ string) error     { return openBrowser(path) }
func exportHTML(path string) (string, error) { return path, nil }
