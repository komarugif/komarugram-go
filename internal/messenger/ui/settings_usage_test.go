// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// Data and Storage opens Storage Usage from its first row; a chat opens its
// breakdown, the decoders their integrations, and back comes back the way
// it went, to the main page last.
func TestUsageNavigation(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(640, 1400))
	p := h.app.settings
	p.items[settingsData].click.Click()
	h.frame(nil)
	if p.section != settingsData {
		t.Fatal("missing data page")
	}
	p.items[settingsStorage].click.Click()
	h.until("usage", func() bool { return p.usage.snap != nil })
	h.frame(nil)
	u := &p.usage
	if p.section != settingsStorage || u.totals.Bytes == 0 {
		t.Fatal("missing account totals")
	}
	if u.avatar == nil {
		t.Fatal("the chats have no photos, only initials")
	}
	u.filter.SetText("week")
	h.frame(nil)
	if len(u.visible) != 1 {
		t.Fatal(u.visible)
	}
	u.chatRows[0].click.Click()
	h.frame(nil)
	if u.detail == nil || u.detail.Title != "Weekend plans" {
		t.Fatal(u.detail)
	}
	p.backUsage()
	h.frame(nil)
	if u.detail != nil || p.section != settingsStorage {
		t.Fatal("lost storage page")
	}
	u.decoders.click.Click()
	h.frame(nil)
	if p.section != settingsIntegrations {
		t.Fatal("the decoders did not open their integrations")
	}
	p.goBack(h.context())
	h.frame(nil)
	if p.section != settingsStorage || u.snap == nil {
		t.Fatal("back from the integrations did not come to the storage")
	}
	p.backUsage()
	h.frame(nil)
	if p.section != settingsData {
		t.Fatal("back skipped data page")
	}
	p.goBack(h.context())
	h.frame(nil)
	if p.section != settingsMain {
		t.Fatal("back did not reach the main page")
	}
	if u.avatar == nil {
		t.Fatal("leaving the page dropped the chats' photos")
	}
	if got := p.usageSubtitle(h.app.catalog()); got == h.app.catalog().T("usage.usage") {
		t.Fatalf("the row of Data and Storage forgot the total: %q", got)
	}
}

func TestRenderStorageUsage(t *testing.T) {
	dir := os.Getenv("USAGE_PNG_DIR")
	if dir == "" {
		t.Skip("set USAGE_PNG_DIR")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, variant := range []string{"dark", "narrow", "chat", "selected", "loading", "empty", "unknown", "failure", "large", "apps", "ring", "row", "chats", "mark"} {
		t.Run(variant, func(t *testing.T) {
			rendering(t, func(t *testing.T) {
				prefs := newSettingsPrefs(t)
				size := image.Pt(820, 2400)
				if variant == "dark" || variant == "chat" || variant == "large" {
					if err := prefs.SetTheme(preferences.ThemeDark); err != nil {
						t.Fatal(err)
					}
					if err := prefs.SetLanguage("en"); err != nil {
						t.Fatal(err)
					}
				}
				if variant == "narrow" {
					size.X = 410
				}
				h := newSettingsApp(t, prefs, Services{}, false, size)
				h.show(settingsStorage)
				u := &h.app.settings.usage
				h.until("usage", func() bool { return u.snap != nil })
				path := filepath.Join(dir, "usage-"+variant+".png")
				switch variant {
				case "loading":
					u.snap = nil
					u.pending = make(chan model.StorageSnapshot)
				case "empty":
					u.snap.Accounts[0] = model.AccountStorage{ID: u.current}
					u.rebuild()
				case "failure":
					u.snap.Partial = true
					u.snap.Accounts[0].Locked = true
					u.snap.Accounts[1].Failed = true
					u.scope = 1
					u.rebuild()
				case "unknown":
					u.snap.Volumes[0].Capacity = 0
					u.expanded = true
					size.Y = 2900
					h.size = size
				case "large":
					u.snap.Volumes = append(u.snap.Volumes, model.StorageVolume{Capacity: 8 << 40, Free: 3 << 40, Used: 2 << 40, Estimated: true})
					u.scope = 1
					u.rebuild()
				case "apps":
					// The Mini App profiles of both accounts, and one of
					// earlier versions, under their open head.
					u.scope = 1
					u.rebuild()
					u.appsOpen = true
					size.Y = 2900
					h.size = size
				case "chat":
					u.breakdown(&u.chats[0])
					u.expanded = true
				case "selected":
					u.marks[0].click.Click()
					u.marks[1].click.Click()
					h.frame(nil)
					u.picked[model.StorageVideos] = true
					u.picked[model.StoragePhotos] = true
				case "ring", "row", "chats", "mark":
					h.ready()
					var router input.Router
					frame := func() {
						gtx := h.context()
						gtx.Source = router.Source()
						h.draw(gtx)
						router.Frame(gtx.Ops)
					}
					frame()
					if variant == "ring" {
						// Over the ring's right, a quarter of the way round
						// from its top: the largest category starts there.
						b := semanticsOf(&router).node(t, h.app.catalog().T("usage.chart")).Desc.Bounds
						pos := image.Pt(b.Max.X-u.diameter/16, (b.Min.Y+b.Max.Y)/2)
						router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: layout.FPt(pos)})
					} else if variant == "mark" {
						b := semanticsOf(&router).control(t, semantic.CheckBox, u.chats[0].Title+", "+usageSize(h.app.catalog(), u.chats[0].Bytes)).Desc.Bounds
						router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: center(b)})
					} else if variant == "row" {
						hoverLabel(t, &router, h.app.catalog().T("usage.videos"))
					} else {
						hoverLabel(t, &router, u.chats[0].Title)
					}
					frame()
					time.Sleep(300 * time.Millisecond)
					frame()
					if variant == "mark" && !u.marks[0].click.Hovered() {
						t.Fatal("chat mark did not receive hover")
					}
					if variant == "ring" && u.hover < 0 {
						t.Fatal("ring did not see the pointer")
					}
					win, err := headless.NewWindow(size.X, size.Y)
					if err != nil {
						t.Fatal(err)
					}
					defer win.Release()
					saveInfoFrame(t, win, &h.ops, size, path)
					return
				}
				h.render(path)
			})
		})
	}
}
