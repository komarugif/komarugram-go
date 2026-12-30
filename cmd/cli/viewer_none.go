// SPDX-License-Identifier: Unlicense OR MIT

//go:build nogio

package main

import "komarugram/internal/messenger/cli"

// useViewer leaves the client without a viewer. What it returns runs the client,
// and then end, which ends the process.
func useViewer(*cli.Options) (run func(client, end func())) {
	return func(client, end func()) {
		client()
		end()
	}
}
