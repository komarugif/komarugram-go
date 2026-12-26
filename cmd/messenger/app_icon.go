// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"log"
	"sync"
	"time"

	"komarugram/internal/appicon"
	"komarugram/internal/appwindow"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/install"
	"komarugram/internal/messenger/preferences"
)

// followAppIcon gives the windows of process, or Android's launcher, the icon
// the settings choose, as they change and as the days do. installed has the
// desktop entry or shortcuts follow too.
func followAppIcon(process *appwindow.Host, settings *preferences.Store, installed bool) {
	if !appicon.Offered() {
		return
	}
	var mu sync.Mutex
	var entry string
	launcher := "not told yet"
	// outside tells what is not the client's own: files, programs and Android.
	outside := func() {
		defer crash.Recover("change the icon outside the windows", nil)
		mu.Lock()
		defer mu.Unlock()
		choice := settings.Global().AppIcon
		if name := appicon.Resolve(choice, time.Now()); installed && entry != name {
			if err := install.ShowIcon(name); err != nil {
				log.Printf("the icon of the desktop entry or shortcuts: %v", err)
			} else {
				entry = name
			}
		}
		if launcher != choice {
			launcher = choice
			if err := appicon.SetLauncher(choice); err != nil {
				log.Printf("the launcher's icon: %v", err)
			}
		}
	}
	apply := func() {
		process.SetIcon(appicon.Resolve(settings.Global().AppIcon, time.Now()))
		// Not on the goroutine of the window whose settings changed.
		go outside()
	}
	apply()
	settings.Subscribe(apply)
	go func() {
		defer crash.Recover("follow the day of the icon", nil)
		// An hour at a time: a timer does not count a computer's sleep.
		for range time.Tick(time.Hour) {
			apply()
		}
	}()
}
