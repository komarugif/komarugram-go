// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gio-mw/widget/indicator"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/settingrules"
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
	if p.section != settingsPlayers {
		t.Fatal("the decoders did not open the players")
	}
	p.goBack(h.context())
	h.frame(nil)
	if p.section != settingsStorage || u.snap == nil {
		t.Fatal("back from the players did not come to the storage")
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

// The external integrations open their pages by rows, and back goes up a
// page at a time.
func TestIntegrationsNavigation(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(640, 1400))
	p := h.app.settings
	p.items[settingsIntegrations].click.Click()
	h.frame(nil)
	for _, section := range integrationSections {
		p.items[section].click.Click()
		h.frame(nil)
		if p.section != section {
			t.Fatalf("the row of %d opened %d", section, p.section)
		}
		p.goBack(h.context())
		h.frame(nil)
		if p.section != settingsIntegrations {
			t.Fatalf("back from %d came to %d", section, p.section)
		}
	}
	p.goBack(h.context())
	if p.section != settingsMain {
		t.Fatal("back did not reach the main page")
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
	for _, variant := range []string{"media", "files", "music", "file-clear", "progress", "chat-clear", "profile-clear", "cleanup", "protected", "dark", "narrow", "chat", "selected", "loading", "empty", "unknown", "failure", "large", "apps", "ring", "row", "chats", "mark", "file", "page-last", "rules", "rules-row", "rule-type", "rule-limit", "rule-chat", "rule-exceptions", "rule-exceptions-row", "rule-picker", "messages", "messages-ask", "messages-progress", "messages-row"} {
		t.Run(variant, func(t *testing.T) {
			rendering(t, func(t *testing.T) {
				prefs := newSettingsPrefs(t)
				size := image.Pt(820, 3100)
				if variant == "music" || variant == "rule-exceptions" || variant == "rule-type" || variant == "dark" || variant == "chat" || variant == "large" {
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
				rules := strings.HasPrefix(variant, "rule")
				if rules {
					size = image.Pt(410, 850)
					if err := prefs.SetMediaRules(preferences.MediaRules{Groups: 30, Channels: 7, Stories: 2}); err != nil {
						t.Fatal(err)
					}
				}
				h := newSettingsApp(t, prefs, Services{}, false, size)
				if rules {
					week, forever := model.KeepWeek, model.KeepForever
					account := h.app.settings.accountID()
					h.store.SetStorageException(t.Context(), account, 1, &forever)
					h.store.SetStorageException(t.Context(), account, 5, &week)
				}
				h.show(settingsStorage)
				u := &h.app.settings.usage
				h.until("usage", func() bool { return u.snap != nil })
				path := filepath.Join(dir, "usage-"+variant+".png")
				switch variant {
				case "media", "files", "music", "file-clear":
					h.size = image.Pt(620, 3000)
					if variant == "files" {
						h.size.X = 410
					}
					if variant == "music" {
						u.scope = 1
						u.rebuild()
					}
					h.frame(nil)
					b := &u.browser
					tab := map[string]int{"media": 1, "files": 2, "music": 3, "file-clear": 2}[variant]
					b.tabs.tabs[tab].click.Click()
					h.until("browser page", func() bool { return len(b.page.rows) > 0 })
					b.marks[0].click.Click()
					b.marks[2].click.Click()
					h.frame(nil)
					if variant == "file-clear" {
						h.size = image.Pt(410, 850)
						b.clear.click.Click()
						h.until("file plan", func() bool { return u.cleanup.plan.Run != nil })
					}
				case "progress":
					h.size = image.Pt(410, 850)
					v := &u.cleanup
					v.progress = new(atomic.Int64)
					v.progress.Store(63)
					v.plan.Ordinary.Count = 104
					v.running = make(chan model.CleanupResult)
					v.open()
				case "chat-clear":
					h.size = image.Pt(410, 850)
					u.breakdown(&u.chats[0])
					u.picked[model.StoragePhotos] = true
					u.cleanup.clear.click.Click()
					h.until("chat plan", func() bool { return u.cleanup.plan.Run != nil })
				case "profile-clear":
					u.appsOpen = true
					h.ready()
					u.profiles[u.snap.Shares[0]].click.Click()
					h.frame(nil)
					h.size = image.Pt(410, 850)
				case "cleanup", "protected":
					h.size = image.Pt(410, 850)
					u.cleanup.clear.click.Click()
					h.until("cleanup", func() bool { return u.cleanup.plan.Run != nil })
					if variant == "protected" {
						u.cleanup.include.click.Click()
						h.frame(nil)
					}
				case "messages", "messages-ask", "messages-progress":
					h.size = image.Pt(410, 850)
					if variant == "messages-progress" {
						u.breakdown(&u.chats[0])
						h.frame(nil)
					}
					u.messages.row.click.Click()
					h.frame(nil)
					if variant != "messages" {
						u.messages.keep.SetValue(365)
						u.messages.next.click.Click()
						h.until("messages plan", func() bool { return u.messages.plan.Run != nil })
					}
					if variant == "messages-progress" {
						u.messages.progress = new(atomic.Int64)
						u.messages.progress.Store(1500)
						u.messages.running, u.messages.stop, u.messages.bar = make(chan model.CleanupResult), func() {}, indicator.Linear()
					}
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
					size.Y = 3600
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
					size.Y = 3600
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
				case "page-last":
					h.size = image.Pt(620, 3200)
					b := &u.browser
					h.frame(nil)
					b.tabs.tabs[1].click.Click()
					h.until("browser page", func() bool { return len(b.page.rows) > 0 })
					u.loadPage((len(b.page.list)-1)/storagePageSize*storagePageSize, b.page.list)
					h.until("last page", func() bool { return b.pending == nil })
				case "rules":
					h.size = image.Pt(410, 2700)
					u.snap.Accounts[0].Held = 700 << 20
				case "rule-type":
					u.rules.rows[model.RuleGroups].click.Click()
					h.frame(nil)
				case "rule-limit":
					u.rules.limit.click.Click()
					h.frame(nil)
				case "rule-chat":
					u.breakdown(&u.chats[0])
					h.frame(nil)
					u.rules.chat.click.Click()
					h.frame(nil)
				case "rule-exceptions", "rule-picker":
					u.rules.exceptions.click.Click()
					h.frame(nil)
					if variant == "rule-picker" {
						u.rules.add.click.Click()
						h.frame(nil)
					}
				case "ring", "row", "chats", "mark", "file", "rules-row", "rule-exceptions-row", "messages-row":
					switch variant {
					case "rules-row", "messages-row":
						size = image.Pt(410, 2700)
						if variant == "messages-row" {
							size.Y = 3300
						}
						h.size = size
					case "rule-exceptions-row":
						u.rules.exceptions.click.Click()
						h.frame(nil)
					}
					if variant == "file" {
						size = image.Pt(620, 3000)
						h.size = size
						h.frame(nil)
						u.browser.tabs.tabs[1].click.Click()
						h.until("browser page", func() bool { return len(u.browser.page.rows) > 0 })
						u.browser.marks[0].click.Click()
					}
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
						b := semanticsOf(&router).control(t, semantic.CheckBox, u.chats[0].Title+", "+settingrules.UsageSize(h.app.catalog(), u.chats[0].Bytes)).Desc.Bounds
						router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: center(b)})
					} else if variant == "file" {
						// The second row, whose name starts as the first's.
						l := h.app.catalog()
						item := u.browser.page.rows[1].item
						b := semanticsOf(&router).control(t, semantic.CheckBox, l.T(settingrules.UsageKeys[item.Category])+" · 2, "+settingrules.UsageSize(l, item.Bytes)).Desc.Bounds
						router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: center(b)})
					} else if variant == "rules-row" {
						hoverLabel(t, &router, h.app.catalog().T("usage.limit"))
					} else if variant == "messages-row" {
						hoverLabel(t, &router, h.app.catalog().T("messages.clear"))
					} else if variant == "rule-exceptions-row" {
						e := u.exceptionRows(h.app.catalog(), false)[1]
						hoverLabel(t, &router, e.Title+", "+e.name)
					} else if variant == "row" {
						hoverLabel(t, &router, h.app.catalog().T("usage.videos"))
					} else {
						hoverLabel(t, &router, u.chats[0].Title)
					}
					frame()
					time.Sleep(300 * time.Millisecond)
					frame()
					if variant == "rule-exceptions-row" && !u.rules.listed[1].click.Hovered() {
						t.Fatal("exception row did not receive hover")
					}
					if variant == "mark" && !u.marks[0].click.Hovered() {
						t.Fatal("chat mark did not receive hover")
					}
					if variant == "file" && !u.browser.marks[1].click.Hovered() {
						t.Fatal("file row did not receive hover")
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

func TestUsageCleanup(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(640, 1400))
	h.show(settingsStorage)
	u := &h.app.settings.usage
	h.until("usage", func() bool { return u.snap != nil })
	before := u.totals
	u.picked[model.StoragePhotos] = true
	v := &u.cleanup
	v.clear.click.Click()
	h.frame(nil)
	h.until("plan", func() bool { return v.plan.Run != nil })
	if v.plan.Ordinary != before.Categories[model.StoragePhotos] {
		t.Fatal(v.plan)
	}
	v.confirm.click.Click()
	h.until("refresh", func() bool { return !v.dialog.Shown() && u.pending == nil && u.totals.Bytes < before.Bytes })
	if u.totals.Bytes != before.Bytes-before.Categories[model.StoragePhotos].Bytes {
		t.Fatal(u.totals)
	}
	v.clear.click.Click()
	h.frame(nil)
	h.until("plan", func() bool { return v.plan.Run != nil })
	v.confirm.click.Click()
	h.until("protected only", func() bool { return !v.dialog.Shown() && u.totals.Bytes == before.Protected })
	v.clear.click.Click()
	h.frame(nil)
	h.until("last plan", func() bool { return v.plan.Run != nil })
	v.include.click.Click()
	h.frame(nil)
	if !v.irreversible || v.running != nil {
		t.Fatal("missing separate confirmation")
	}
	v.confirm.click.Click()
	h.until("empty", func() bool { return u.totals.Bytes == 0 })
}

func TestUsageCleanupChats(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(640, 1400))
	h.show(settingsStorage)
	u := &h.app.settings.usage
	h.until("usage", func() bool { return u.snap != nil })
	v := &u.cleanup
	before := u.totals.Bytes
	// The chat action ignores category boxes in the account's overview.
	u.picked[model.StorageVoice] = true
	u.marks[0].click.Click()
	u.marks[1].click.Click()
	h.frame(nil)
	expected := u.chats[0].Bytes + u.chats[1].Bytes
	v.chats.click.Click()
	h.until("chat plan", func() bool { return v.plan.Run != nil })
	if v.plan.Ordinary.Bytes+v.plan.Protected.Bytes != expected {
		t.Fatal(v.plan)
	}
	v.cancel.click.Click()
	h.until("cancel", func() bool { return !v.dialog.Shown() })
	if u.totals.Bytes != before {
		t.Fatal("cancel cleared data")
	}
	u.chatRows[0].click.Click()
	h.frame(nil)
	if u.detail == nil {
		t.Fatal("chat did not open")
	}
	n := u.detail.Categories[model.StoragePhotos].Bytes
	u.picked[model.StoragePhotos] = true
	v.clear.click.Click()
	h.frame(nil)
	h.until("single chat plan", func() bool { return v.plan.Run != nil })
	if v.plan.Ordinary.Bytes != n {
		t.Fatal(v.plan)
	}
	v.confirm.click.Click()
	h.until("single chat cleared", func() bool { return u.totals.Bytes == before-n })
}

func TestUsageBrowser(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(640, 1400))
	h.show(settingsStorage)
	u := &h.app.settings.usage
	h.until("usage", func() bool { return u.snap != nil })
	h.frame(nil)
	before := u.totals.Bytes
	b := &u.browser
	b.tabs.tabs[1].click.Click()
	h.until("media page", func() bool { return len(b.page.rows) == storagePageSize })
	if !b.page.rows[0].hasPreview {
		t.Fatal("missing local thumbnail")
	}
	first := b.page.rows[0].item
	b.marks[0].click.Click()
	h.frame(nil)
	b.next.click.Click()
	h.until("next page", func() bool { return b.page.start == storagePageSize })
	second := b.page.rows[0].item
	b.marks[0].click.Click()
	h.frame(nil)
	b.prev.click.Click()
	h.until("first page", func() bool { return len(b.page.rows) > 0 && b.page.start == 0 })
	if b.page.rows[0].item.Key != first.Key || b.bytes != first.Bytes+second.Bytes {
		t.Fatal("unstable selection")
	}
	b.tabs.tabs[3].click.Click()
	h.until("music", func() bool { return len(b.page.rows) > 0 && b.page.rows[0].item.Category == model.StorageMusic })
	b.marks[0].click.Click()
	h.frame(nil)
	want := b.bytes
	b.clear.click.Click()
	h.until("file selection", func() bool { return u.cleanup.plan.Run != nil })
	if u.cleanup.plan.Ordinary.Count != 3 || u.cleanup.plan.Ordinary.Bytes != want {
		t.Fatal(u.cleanup.plan)
	}
	u.cleanup.confirm.click.Click()
	h.until("selection cleared", func() bool { return u.totals.Bytes == before-want })
}

// The page stays where it is scrolled to while a page of files is read, a
// short last one included, and while the storage is counted again, which
// leaves open what was.
func TestUsageStays(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(640, 900))
	h.show(settingsStorage)
	p := h.app.settings
	u := &p.usage
	h.until("usage", func() bool { return u.snap != nil })
	h.frame(nil)
	b := &u.browser
	b.tabs.tabs[1].click.Click()
	h.frame(nil)
	length := p.list.Position.Length
	p.list.Position.BeforeEnd, p.list.Position.Offset = true, length
	h.frame(nil)
	still := func(what string, done func() bool) {
		t.Helper()
		offset := -1
		h.until(what, func() bool {
			if p.list.Position.Length != length {
				t.Fatalf("%s: the page is %d high, it was %d", what, p.list.Position.Length, length)
			}
			if offset >= 0 && p.list.Position.Offset != offset {
				t.Fatalf("%s: scrolled from %d to %d", what, offset, p.list.Position.Offset)
			}
			offset = p.list.Position.Offset
			return done()
		})
	}
	still("first page", func() bool { return b.pending == nil && len(b.page.rows) == storagePageSize })
	last := (len(b.page.list) - 1) / storagePageSize * storagePageSize
	if len(b.page.list)%storagePageSize == 0 {
		t.Fatal("the demo's last page is a full one")
	}
	for b.start < last {
		b.next.click.Click()
		h.frame(nil)
		start := b.start
		still("next page", func() bool { return b.pending == nil && b.page.start == start })
	}
	if n := len(b.page.rows); n == 0 || n >= storagePageSize {
		t.Fatalf("%d rows on the last page", n)
	}
	generation := u.snap
	u.refresh.click.Click()
	h.frame(nil)
	still("refresh", func() bool { return u.pending == nil && b.pending == nil && u.snap != generation })
	if !b.browsing() || b.page.start != last || len(b.page.rows) == 0 {
		t.Fatalf("the refresh left the page: at %d, it was %d", b.page.start, last)
	}
}
