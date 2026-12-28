// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/settingrules"
)

// What downloads on its own is changed by the dialog of a type of chats, and
// only when saved; Back closes the dialog before the page.
func TestAutoDownloadSettings(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(640, 1100))
	h.show(settingsData)
	h.frame(nil)
	p := h.app.settings
	v := &p.autoload
	closed := func() bool { return !v.dialog.Shown() }
	open := func(peer model.AutoPeer) {
		t.Helper()
		v.rows[peer].click.Click()
		h.frame(nil)
		if !v.dialog.Shown() || v.peer != peer {
			t.Fatal("no dialog")
		}
	}
	l := localization.For("en")
	if got := settingrules.AutoText(l, h.prefs.Global().AutoDownload.Channels); got != "Photos, GIFs" {
		t.Fatalf("by default: %q", got)
	}
	open(model.AutoChannels)
	v.kinds.SetValues([]string{"autoload.videos"})
	v.cancel.click.Click()
	h.until("cancelled", closed)
	open(model.AutoChannels)
	p.goBack(h.context())
	h.until("closed by Back", closed)
	if a := h.prefs.Global().AutoDownload; a != (preferences.AutoDownload{}) || p.section != settingsData {
		t.Fatalf("changed without being saved: %+v", a)
	}
	open(model.AutoChannels)
	v.kinds.SetValues([]string{"autoload.photos", "autoload.videos"})
	v.limit.SetValue(50)
	v.save.click.Click()
	h.until("saved", closed)
	a := h.prefs.Global().AutoDownload
	if a != (preferences.AutoDownload{Channels: preferences.AutoDownloadRule{NoGIFs: true, Videos: true, LimitMB: 50}}) {
		t.Fatalf("%+v", a)
	}
	if got := settingrules.AutoText(l, a.Channels); got != "Photos, Videos up to 50 MB" {
		t.Fatalf("%q", got)
	}
}
