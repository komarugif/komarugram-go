// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"errors"
	"log"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/ui"
	"komarugram/internal/mpris"
)

// startMediaControls shows what the client plays in the desktop's media
// controls, the MPRIS player of Linux and FreeBSD desktops (docs/MPRIS.md),
// and returns them, with what takes them off the bus. They are nil, and
// close does nothing, where there is no such player.
func startMediaControls(prefs *preferences.Store, identity string) (*ui.MediaControls, func()) {
	media := ui.NewMediaControls(func() localization.Catalog { return localization.For(prefs.Global().Language) })
	service, err := mpris.Start(mpris.Options{
		Name:         "komarugram",
		Identity:     identity,
		DesktopEntry: "komarugram-go",
	}, media)
	if err != nil {
		if !errors.Is(err, mpris.ErrUnsupported) {
			log.Print(err)
		}
		return nil, func() {}
	}
	media.SetChanged(service.Changed)
	return media, service.Close
}
