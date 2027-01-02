// SPDX-License-Identifier: Unlicense OR MIT

//go:build !nogio

package main

import (
	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/cli"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/ui"
)

// useViewer gives the client the media viewer, in windows of its own. What it
// returns runs the client, and then end, which ends the process.
func useViewer(options *cli.Options) (run func(client, end func())) {
	prefs := options.Preferences
	appwindow.SetLanguage(prefs.Global().Language)
	prefs.Subscribe(func() { appwindow.SetLanguage(prefs.Global().Language) })
	ui.ApplyGraphics(prefs.Global().Graphics)

	// The windows' loop has the main goroutine, as macOS needs, and the hold
	// keeps the process for the terminal: windows come and go.
	windows := new(appwindow.Host)
	release := windows.Hold()
	options.View = func(store cli.Store, m model.Message, known []model.Message) error {
		if !hasDisplay() {
			return cli.ErrNoDisplay
		}
		if !ui.ViewerPlays(prefs, m) {
			return cli.ErrNotPlayed
		}
		windows.Open(ui.ViewerSpec(prefs, store, store, m, known))
		return nil
	}
	options.CloseViews = windows.CloseAll
	options.Open = closingWindows(windows, options.Open)
	return func(client, end func()) {
		windows.BeforeExit = end
		go func() {
			defer release()
			client()
			// What is open still, as after a panic, closes with the client.
			windows.CloseAll()
		}()
		windows.Main()
	}
}

// closingWindows is open with the windows closed before each account it
// opened: they read its store.
func closingWindows(windows *appwindow.Host, open func(string, func()) (*cli.Session, error)) func(string, func()) (*cli.Session, error) {
	return func(id string, changed func()) (*cli.Session, error) {
		s, err := open(id, changed)
		if err != nil {
			return nil, err
		}
		stop := s.Close
		s.Close = func() {
			windows.CloseAll()
			if stop != nil {
				stop()
			}
		}
		return s, nil
	}
}
