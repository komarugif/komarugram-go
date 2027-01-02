// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/gpu"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"komarugram/internal/messenger/emojipacks"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/messenger/shortcuts"
	"komarugram/internal/wallpaper"
	"komarugram/pkg/player"
)

// Exercise the controls through the same settings page and account store as the demo.
func TestFolderSettingsActions(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(900, 700))
	p := h.app.settings
	p.items[settingsFolders].click.Click()
	h.frame(nil)
	if p.section != settingsFolders {
		t.Fatal("folder settings did not open")
	}
	v := p.folders
	v.create.click.Click()
	h.frame(nil)
	if !v.draft {
		t.Fatal("creation form did not open")
	}
	var router input.Router
	drawPage := func() {
		gtx := h.context()
		gtx.Source = router.Source()
		h.draw(gtx)
		router.Frame(gtx.Ops)
	}
	drawPage()
	toggle := func(label string) {
		t.Helper()
		point := layout.FPt(semanticsOf(&router).control(t, semantic.CheckBox, label).Desc.Bounds.Min.Add(image.Pt(4, 4)))
		for _, kind := range []pointer.Kind{pointer.Press, pointer.Release} {
			router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: point})
			drawPage()
		}
	}
	toggle("Группы")
	if v.name.Text() != "Группы" {
		t.Fatalf("automatic name: %q", v.name.Text())
	}
	toggle("Каналы")
	if v.name.Text() != "" {
		t.Fatalf("two types still suggest %q", v.name.Text())
	}
	toggle("Группы")
	if v.name.Text() != "Каналы" {
		t.Fatalf("changing the single type: %q", v.name.Text())
	}
	v.name.editor.SetText("Work")
	toggle("Каналы")
	v.leaveDraft(h.context(), localization.For("ru"), nil)
	v.save.click.Click()
	drawPage()
	if !v.draft || !v.invalidTypes || v.pending != nil {
		t.Fatal("empty selection was accepted")
	}
	toggle("Группы")
	toggle("Каналы")
	if v.name.Text() != "Work" || v.invalidTypes {
		t.Fatal("lost custom name or selection")
	}
	v.leaveDraft(h.context(), localization.For("ru"), nil)
	v.save.click.Click()
	h.frame(nil)
	h.until("created folder", func() bool { return v.pending == nil && !v.draft })
	folders := h.store.Folders()
	last := folders[len(folders)-1]
	if last.Title != "Work" || !last.Contains(model.Chat{Kind: model.KindGroup}) || !last.Contains(model.Chat{Kind: model.KindChannel}) || last.Contains(model.Chat{Kind: model.KindBot}) {
		t.Fatalf("created folder: %v", last)
	}
	// Feed the list a pointer drag in its own coordinates, just as the
	// settings scroll container does after transforming input to the card.
	l := localization.For("ru")
	frame := func() {
		settleBubble()
		gtx := h.context()
		gtx.Source = router.Source()
		v.update(gtx, p, l)
		v.layoutList(gtx, l, false)
		router.Frame(gtx.Ops)
	}
	frame()
	height := h.context().Dp(menuSettingsRowHeight)
	send := func(kind pointer.Kind, row int) {
		router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(12, float32(height*row+height/2))})
		frame()
	}
	send(pointer.Move, len(folders)-1)
	if !v.edits[last.ID].handleHover.Update(router.Source()) {
		t.Fatal("hover over the drag handle did not reach its row")
	}
	send(pointer.Press, len(folders)-1)
	send(pointer.Move, 0)
	send(pointer.Release, 0)
	h.until("reordered folders", func() bool { return v.pending == nil })
	folders = h.store.Folders()
	if v.draft || folders[0].ID != 0 || folders[1].ID != last.ID {
		t.Fatalf("drag across the fixed row: %v", model.FolderIDs(folders))
	}
}

// Search and multiple selection share the same recipients list as forwarding.
func TestFolderEditorRecipients(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(900, 1100))
	h.show(settingsFolders)
	v := h.app.settings.folders
	folder := h.store.Folders()[2]
	v.edits[folder.ID].click.Click()
	h.frame(nil)
	if v.base == nil || v.name.Text() != folder.Title {
		t.Fatal("did not open the chosen folder")
	}
	v.chooseIcon.click.Click()
	h.frame(nil)
	v.iconButtons["💼"].click.Click()
	h.frame(nil)
	h.until("chosen icon", func() bool { return !v.iconDialog.Shown() })
	v.includePeers.click.Click()
	h.frame(nil)
	p := &v.peers
	l := localization.For("ru")
	for _, picker := range []*chatPickerList{&h.app.history.forwarding.chatPickerList, &h.app.viewer.share.picker.chatPickerList, &p.chatPickerList} {
		picker.search.SetText("  @GoNeWs  ")
		hits := picker.targets(h.context(), h.store.Chats(), nil, l)
		if len(hits) != 1 || hits[0].ID != 4 {
			t.Fatalf("username search: %v", hits)
		}
	}
	pick := func(query string, id int64) {
		t.Helper()
		p.search.SetText(query)
		h.frame(nil)
		hits := p.targets(h.context(), p.chats, nil, l)
		if len(hits) != 1 || hits[0].ID != id || p.rows[id] == nil {
			t.Fatalf("search %q: %v", query, hits)
		}
		p.rows[id].click.Click()
		h.frame(nil)
	}
	p.chips.chip(3).click.Click() // Channels
	pick("GoNeWs", 4)
	p.search.SetText("@ANNA_S")
	h.frame(nil)
	if hits := p.targets(h.context(), p.chats, nil, l); len(hits) != 0 {
		t.Fatal("a name match escaped the channel filter")
	}
	p.chips.chip(1).click.Click() // Private chats
	pick("@ANNA_S", 2)
	p.apply.click.Click()
	h.frame(nil)
	h.until("picker closed", func() bool { return !p.modal.Shown() })
	if !slices.Equal(v.working.Included, []int64{4, 2}) {
		t.Fatal(v.working.Included)
	}
	v.excludePeers.click.Click()
	h.frame(nil)
	pick("@GoNews", 4)
	p.cancel.click.Click()
	h.frame(nil)
	h.until("cancelled selection", func() bool { return !p.modal.Shown() })
	if len(v.working.Excluded) != 0 || !slices.Equal(v.working.Included, []int64{4, 2}) {
		t.Fatal("cancel changed draft")
	}
	v.excludePeers.click.Click()
	h.frame(nil)
	pick("GoNews", 4)
	p.apply.click.Click()
	h.frame(nil)
	h.until("exclusions applied", func() bool { return !p.modal.Shown() })
	v.types.SetValues(nil)
	v.excludeTypes.SetValues([]string{"folders.read", "folders.archived"})
	// The network error leaves the draft in place so a retry uses the same selections.
	v.store = offlineFolderWriter{v.store}
	h.app.openSection(h.context(), section{kind: sectionDownloads})
	if h.app.section.kind != sectionSettings || !v.saveDialog.Shown() {
		t.Fatal("left the editor before confirming")
	}
	v.save.click.Click()
	h.frame(nil)
	h.until("save failure", func() bool { return v.pending == nil })
	if h.app.section.kind != sectionSettings || !v.draft || !slices.Equal(v.definition().Excluded, []int64{4}) || h.store.Folders()[2].ExcludeRead {
		t.Fatal("failed save lost or published the draft")
	}
	v.store = h.store
	h.app.openSection(h.context(), section{kind: sectionDownloads})
	if h.app.section.kind != sectionSettings || !v.saveDialog.Shown() {
		t.Fatal("left the editor before confirming")
	}
	v.save.click.Click()
	h.frame(nil)
	h.until("folder edits saved", func() bool { return v.pending == nil && !v.draft })
	if h.app.section.kind != sectionDownloads {
		t.Fatal("did not resume requested navigation")
	}
	got := h.store.Folders()[2]
	if got.Emoticon != "💼" || !slices.Equal(got.Included, []int64{2}) || !slices.Equal(got.Excluded, []int64{4}) || !got.ExcludeRead || !got.ExcludeArchived || got.FolderTypes != (model.FolderTypes{}) {
		t.Fatalf("saved %v", got)
	}
}

// Leaving through either navigation menu honours the folder editor's decision.
func TestFolderEditorMenuExit(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(1400, 1200))
	h.show(settingsFolders)
	a, v := h.app, h.app.settings.folders
	f := h.store.Folders()[1]
	v.edits[f.ID].click.Click()
	h.frame(nil)
	v.includePeers.click.Click()
	h.frame(nil)
	v.peers.rows[2].click.Click()
	h.frame(nil)
	dest := drawerKey{section: section{kind: sectionAll}}
	gtx := h.context()
	shown, overflow := splitSidebarEntries(navigationEntries(navigationSlots(false, false, a.catalog()), h.store.Folders(), h.store.Chats(), false, a.catalog()))
	a.sidebar.Layout(gtx, a.section, shown, overflow, a.catalog())
	a.sidebar.buttons[dest].click.Click()
	a.Update(h.context())
	if a.section.kind != sectionSettings || !v.saveDialog.Shown() {
		t.Fatal("sidebar bypassed the folder editor")
	}
	v.stay.click.Click()
	h.frame(nil)
	h.until("returned to editor", func() bool { return !v.saveDialog.Shown() })
	if !v.draft || !v.peers.modal.Shown() || !v.peers.selection[2] || v.afterLeave != nil {
		t.Fatal("stay lost draft or queued a transition")
	}
	dest = drawerKey{section: section{kind: sectionFolder, folder: f.ID}}
	a.drawer.row(dest).click.Click()
	a.layoutDrawer(h.context())
	if a.section.kind != sectionSettings || !v.saveDialog.Shown() {
		t.Fatal("drawer bypassed the folder editor")
	}
	v.discard.click.Click()
	h.frame(nil)
	if a.section != dest.section || v.draft || !h.store.Folders()[1].SameRules(f) {
		t.Fatal("discard did not resume the chosen navigation")
	}
}

type offlineFolderWriter struct{ model.FolderManager }

func (offlineFolderWriter) SaveFolder(context.Context, *model.Folder, model.Folder) error {
	return errors.New("offline")
}

type emptyFolderList struct{ model.FolderManager }

func (emptyFolderList) Folders() []model.Folder { return []model.Folder{{}} }

type staticAccounts []model.AccountInfo

func (a staticAccounts) All() []model.AccountInfo { return a }
func (staticAccounts) Open(string)                {}
func (staticAccounts) Add()                       {}
func (staticAccounts) LogOut(string)              {}
func (staticAccounts) Subscribe(func()) func()    { return func() {} }

// TestRenderSettingsAccounts draws the settings as a window of the client
// has them, the main page with a list of saved accounts, and saves a
// screenshot, for looking at it. SETTINGS_SECTION=appearance, menus,
// shortcuts, shortcut-record, chats, notify, privacy, privacy-phone,
// privacy-phone-compact, privacy-phone-small, privacy-exceptions, visibility,
// premium, integrations, integrations-players, integrations-browser,
// integrations-recognition, header-scrolled, header-scrolled-dark,
// header-two-lines (the header over a section scrolled), proxy, power or
// about draws that section instead; wallpapers, the chats' section under the gallery of
// wallpapers:
//
//	SETTINGS_PNG=/tmp/settings.png go test ./internal/messenger/ui -run RenderSettingsAccounts
//
// The window is the client's (newSettingsApp): what a section shows is
// set in the preferences, as the user sets it, and only what comes from
// the system or from Telegram is set on the page.
func TestRenderSettingsAccounts(t *testing.T) { rendering(t, settingsAccountsRender) }

func settingsAccountsRender(t *testing.T) {
	out := os.Getenv("SETTINGS_PNG")
	if out == "" {
		t.Skip("set SETTINGS_PNG to a file name")
	}
	section := os.Getenv("SETTINGS_SECTION")
	photo := image.NewRGBA(image.Rect(0, 0, 160, 160))
	for y := 0; y < 160; y++ {
		for x := 0; x < 160; x++ {
			photo.Set(x, y, color.RGBA{uint8(x), 90, uint8(y), 255})
		}
	}
	accounts := staticAccounts{
		{ID: "1", UserID: 1, Name: "Ада Лавлейс", Username: "ada", Avatar: photo},
		{ID: "2", UserID: 2, Name: "Чарльз Бэббидж", Phone: "+44 20 0000 0000", Open: true},
		{ID: "3", UserID: 3, Name: "Аккаунт 3"},
	}
	prefs := newSettingsPrefs(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(prefs.SetComposer(preferences.ComposerFloating))
	must(prefs.SetComposerBlur(true))
	must(prefs.SetOverlays(preferences.Overlays{Transparency: 30, MenusBlur: true, Shadow: preferences.ShadowDefault}))
	must(prefs.SetWindowBlur(true))
	must(prefs.SetWindowTransparency(40))
	must(prefs.SetViewerBlur(true))
	// The window blurs the desktop by itself, where the compositor could too.
	must(prefs.SetWindowBlurOwn(true))
	// Sound and channels off, to show both states of a switch.
	must(prefs.SetNotify(preferences.Notify{Desktop: true, Name: true, Text: true, Private: true, Groups: true, AllAccounts: true}))
	// A key taken by the desktop, to show the warning.
	taken := shortcuts.Chord{Key: "T", Modifiers: key.ModCtrl | key.ModAlt}
	must(prefs.SetShortcuts(shortcuts.Bindings{"app.theme": {taken}}))
	must(prefs.SetMenus(preferences.Menus{menuMessage: {Order: []string{"delete", "reply"}, Hidden: []string{"repeat"}}, menuSidebar: {Hidden: []string{"profile"}}}))

	proxies := proxy.NewStore("", nil)
	proxies.Add(proxy.Proxy{Kind: proxy.SOCKS5, Host: "127.0.0.1", Port: 2080})
	proxies.Add(proxy.Proxy{Kind: proxy.MTProto, Host: "mt.example.org", Port: 443, Secret: "dddf83f4ddaee1f1171b2e7a6e7403c60d"})
	proxies.Select(proxy.Telegram().ID())
	services := Services{
		Accounts:  accounts,
		AccountID: "1",
		Uninstall: func() {},
		Proxies:   proxies,
		PingProxy: (&pingLog{fail: map[string]error{"mtproto|mt.example.org|443|": context.DeadlineExceeded}}).ping,
	}
	size := image.Pt(900, 1300)
	var show settingsSection
	switch section {
	case "data", "data-auto-hover":
		show, size.Y = settingsData, 860
	case "data-auto", "data-auto-dark":
		show, size = settingsData, image.Pt(640, 1000)
		must(prefs.SetAutoDownload(preferences.AutoDownload{
			Private:  preferences.AutoDownloadRule{Videos: true, Files: true, LimitMB: 500},
			Channels: preferences.AutoDownloadRule{NoPhotos: true, NoGIFs: true},
		}))
		if section == "data-auto-dark" {
			must(prefs.SetTheme(preferences.ThemeDark))
			must(prefs.SetLanguage("en"))
		}
	case "network", "network-hover", "network-tab-hover", "network-dark", "network-reset", "network-empty", "network-narrow":
		show, size = settingsNetwork, image.Pt(640, 1100)
		switch section {
		case "network-reset":
			size.Y = 1300
		case "network-dark":
			size.Y = 1200
			must(prefs.SetTheme(preferences.ThemeDark))
			must(prefs.SetLanguage("en"))
		case "network-narrow":
			size = image.Pt(360, 1580)
		case "network-empty":
			size.Y = 620
		}
	case "storage", "storage-tab-hover":
		show, size.Y = settingsStorage, 1900
	case "folder-links", "folder-link-card", "folder-link-edit", "folder-link-revoke":
		if section == "folder-link-card" {
			t.Chdir("../../..")
		}
		show, size = settingsFolders, image.Pt(640, 800)
	case "app-icon-hover":
		show, size.Y = settingsAppearance, 1050
	case "folders", "folders-empty", "folders-hover":
		show, size.Y = settingsFolders, 700
	case "folder-create", "folder-edit", "folder-tag-colors", "folder-icons", "folder-peers", "folder-save":
		show, size.Y = settingsFolders, 1100
		if section == "folder-peers" {
			size = image.Pt(550, 750)
		}
	case "appearance":
		show, size.Y = settingsAppearance, 2880
		// One font is picked and gone since, the others are the system's.
		must(prefs.SetFonts(preferences.Fonts{Extra: filepath.Join(t.TempDir(), "NotoSansKR-Regular.ttf")}))
		// The packs of a catalog: one to download, one installed and in use.
		t.Setenv(emojipacks.CatalogEnv, emojiPackCatalog(t))
	case "menus":
		show, size.Y = settingsMenuOrder, 5700
	case "shortcuts":
		show, size.Y = settingsShortcuts, 6300
	case "shortcut-record":
		show, size.Y = settingsShortcuts, 900
	case "chats", "chats-ghost", "wallpapers":
		show, size.Y = settingsChats, 2900
		must(prefs.SetAutoRead(preferences.AutoRead{Mentions: true}))
		if section == "chats-ghost" {
			must(prefs.SetGhost(preferences.Ghost{On: true}))
		}
		// The demo's wallpapers and stickers are read from assets.
		t.Chdir("../../..")
		must(prefs.SetChats(preferences.ChatLook{Day: preferences.ChatMode{Theme: "day", Accent: 0xffd46c99}}))
		must(prefs.SetConfirmations(true, false))
		must(prefs.SetComposerInput(false, true))
		must(prefs.SetLook(preferences.Look{BubbleRadius: 8, AvatarCorners: 10, Seconds: true}))
		if section == "wallpapers" {
			size.Y = 900
		}
	case "notify":
		show, size.Y = settingsNotify, 1100
	case "privacy", "privacy-phone", "privacy-phone-compact", "privacy-phone-small", "privacy-exceptions":
		show = settingsPrivacy
		if section == "privacy-phone-small" {
			size = image.Pt(520, 460)
		} else if section != "privacy" {
			size = image.Pt(650, 760)
		}
	case "visibility":
		show, size.Y = settingsVisibility, 4200
		must(prefs.PinVisibility("1", true))
		must(prefs.ChangeVisibility("1", func(v *preferences.Visibility) {
			v.Calm = preferences.Calm{On: true, KeepOnline: true, HidePaid: true}
			v.HidePeerBadges, v.KeepPeerArrows, v.KeepPeerFaces = true, false, true
			v.Ghost = preferences.Ghost{On: true, KeepTyping: true, ReadOnInteract: true, SendLater: true}
			v.Keep = preferences.Keep{Deleted: true, Edits: true}
			v.Filters = preferences.Filters{Enabled: true, Patterns: []preferences.FilterPattern{{Text: "реклама|промокод", CaseInsensitive: true}, {Text: "^#", Reversed: true, Chat: 5}}}
		}))
	case "premium":
		// An account without Premium that has Local Premium on.
		show, size.Y = settingsPremium, 1500
		if os.Getenv("LOCAL_PREMIUM") != "off" {
			must(prefs.SetLocalPremiumOf("1", preferences.LocalPremium(model.LocalPremium{Star: true, Media: true, Pins: true, FolderTags: true, ArchiveMute: true})))
		}
		must(prefs.SetPremiumMediaOf("1", true))
	case "integrations", "integrations-hover":
		show, size.Y = settingsIntegrations, 500
	case "integrations-browser":
		show, size.Y = settingsBrowser, 800
	case "integrations-recognition":
		show, size.Y = settingsRecognition, 1600
	case "header-scrolled", "header-scrolled-dark":
		show, size.Y = settingsPlayers, 640
		if section == "header-scrolled-dark" {
			must(prefs.SetTheme(preferences.ThemeDark))
			must(prefs.SetLanguage("en"))
		}
	case "header-two-lines":
		show, size = settingsRecognition, image.Pt(450, 640)
	case "integrations-players":
		show, size.Y = settingsPlayers, 2300
		// A VLC the user pointed at, and a file that is not mpv.
		must(prefs.SetPlayerPath(player.VLC, "/var/lib/flatpak/exports/bin/org.videolan.VLC"))
		must(prefs.SetPlayerPath(player.MPV, "/usr/bin/ls"))
	case "proxy":
		show, size.Y = settingsProxy, 900
	case "power":
		show, size.Y = settingsPower, 2140
		must(prefs.SetPauseInactive(true))
	case "graphics", "graphics-discrete", "graphics-auto":
		show, size.Y = settingsGraphics, 1340
	case "graphics-d3d11":
		show, size.Y = settingsGraphics, 900
	case "about":
		show = settingsAbout
	}

	if phone := renderSize(size, 1.25); phone != size {
		// The sections are drawn whole, and wrap to more in it.
		size = image.Pt(phone.X, max(phone.Y, size.Y*3/2))
	}
	if code := os.Getenv("SETTINGS_LANGUAGE"); code != "" {
		must(prefs.SetLanguage(code))
	}
	h := newSettingsApp(t, prefs, services, true, size)
	p := h.app.settings
	// What Telegram says of the account: the premium section draws it
	// both ways.
	if section == "premium" {
		p.premium = plainPremium{}
		if os.Getenv("PREMIUM_ACTIVE") == "on" {
			p.premium = activePremium{}
		}
	}
	// What the desktop takes of the keys: KDE's, with one of them taken.
	report := shortcuts.SystemReport{KDE: true, PortalVersion: 2, Occupied: map[shortcuts.Chord]bool{taken: true}}
	p.shortcuts.check = func(context.Context, []shortcuts.Chord) shortcuts.SystemReport { return report }
	// Offline: the pictures GitHub gives stay the icons in their place.
	p.about.fetch = func(context.Context, string) ([]byte, error) { return nil, errors.New("offline") }
	// A system where both the window and the compositor can blur, and
	// where the window may draw its own frame: every choice of the
	// appearance shown.
	p.windowBlurChoice = func() bool { return true }
	p.windowOwnFrameSupported = func() bool { return true }
	p.windowTransparencyAvailable = func() bool { return true }
	// Windows 7 without Aero, its glass as the Basic theme left it: the
	// color of the windows is offered.
	// Where the icon can be chosen: on every system, for renders to agree.
	if p.appIcon.choice == nil {
		p.appIcon.choice, p.appIcon.choose = func() string { return prefs.Global().AppIcon }, func(name string) { must(prefs.SetAppIcon(name)) }
	}
	p.windowColor.offered = func() bool { return true }
	p.windowColor.system = func() uint32 { return wallpaper.WindowColors[0] }
	if p.about.openCommunity == nil {
		p.about.openCommunity = func() {}
	}

	switch section {
	case "graphics", "graphics-discrete", "graphics-auto":
		// Wayland on a laptop with two GPUs, Vulkan with the automatic
		// choice, which remembered the Intel one, the devices listed;
		// graphics-discrete, the NVIDIA one chosen; graphics-auto, the API
		// chosen automatically, which drew with Vulkan.
		g := preferences.Graphics{API: preferences.GraphicsVulkan, Auto: toVulkanDevice(testIntel)}
		switch section {
		case "graphics-discrete":
			g.Vulkan = toVulkanDevice(testNVIDIA)
		case "graphics-auto":
			g.API = preferences.GraphicsAuto
		}
		var listings atomic.Int32
		p.graphics = newTestGraphicsView(&g, &listings)
		p.graphics.info = func() gpu.DeviceInfo {
			return gpu.DeviceInfo{API: "Vulkan 1.4.354", Device: "Intel(R) Graphics (ADL GT2) (8086:4626)", Driver: "26.1.6"}
		}
		p.graphics.list()
		h.until("graphics devices listed", func() bool {
			p.graphics.mu.Lock()
			defer p.graphics.mu.Unlock()
			return p.graphics.done
		})
	case "graphics-d3d11":
		// Windows on a laptop with two GPUs, the NVIDIA one chosen.
		g := preferences.Graphics{D3D11: preferences.D3D11Adapter{VendorID: testD3D11NVIDIA.VendorID, DeviceID: testD3D11NVIDIA.DeviceID, Name: testD3D11NVIDIA.Name, Kind: uint8(testD3D11NVIDIA.Kind)}}
		p.graphics = newTestAdapterView(&g, new(atomic.Int32))
		p.graphics.info = func() gpu.DeviceInfo {
			return gpu.DeviceInfo{API: "Direct3D 11", Device: "NVIDIA GeForce RTX 3050 Laptop GPU (10de:25a5)", Driver: "32.0.15.6109"}
		}
	}

	if show != settingsMain {
		h.show(show)
		if show == settingsStorage {
			h.until("storage", func() bool { return p.usage.snap != nil })
		}
	}
	switch section {
	case "data-auto", "data-auto-dark":
		p.autoload.rows[model.AutoPrivate].click.Click()
	case "network-dark", "network-reset":
		p.network.scopes.tabs[1].click.Click()
		h.frame(nil)
		if section == "network-reset" {
			p.network.reset.click.Click()
			h.frame(nil)
		}
	case "network-empty":
		p.network.meter.Reset(p.accountID(), false, time.Now())
	case "privacy-phone", "privacy-phone-compact", "privacy-phone-small", "privacy-exceptions":
		v := p.cloudPrivacy
		v.rows[0].click.Click()
		h.frame(nil)
		h.until("phone privacy", func() bool { return v.dialog != nil && v.dialog.loaded })
		d := v.dialog
		switch section {
		case "privacy-phone-compact":
			expanded := d.modal.height.target
			d.audience.SetValue(model.PrivacyEveryone)
			d.draft.Rule.Audience = model.PrivacyEveryone
			h.frame(nil)
			if d.modal.height.target >= expanded || d.scroll.Position.BeforeEnd {
				t.Fatalf("compact mode should fit and shrink the dialog: height %d, expanded %d, more below %t", d.modal.height.target, expanded, d.scroll.Position.BeforeEnd)
			}
		case "privacy-phone-small":
			maxHeight := size.Y - h.context().Dp(32)
			if d.modal.height.target != maxHeight || !d.scroll.Position.BeforeEnd {
				t.Fatalf("small window should constrain the dialog and scroll: height %d, limit %d, more below %t", d.modal.height.target, maxHeight, d.scroll.Position.BeforeEnd)
			}
			h.frame(func(gtx layout.Context) { d.scroll.ScrollBy(gtx, float32(size.Y)) })
			h.until("end of the privacy form", func() bool { return !d.scroll.Position.BeforeEnd })
		case "privacy-exceptions":
			d.allow.click.Click()
			h.frame(nil)
		}
	case "folder-links", "folder-link-card", "folder-link-edit", "folder-link-revoke":
		f := model.Folder{ID: 8, Title: "Разработка", Included: []int64{3, 4, 8, 2}}
		must(h.store.SaveFolder(t.Context(), nil, f))
		_, err := h.store.SaveFolderLink(t.Context(), f, nil, model.FolderLink{Title: "Для команды", Peers: []int64{3, 4}})
		must(err)
		f = h.store.Folders()[len(h.store.Folders())-1]
		_, err = h.store.SaveFolderLink(t.Context(), f, nil, model.FolderLink{Title: "Каналы о дизайне", Peers: []int64{8}})
		must(err)
		v := p.folders
		v.begin(h.context(), p, &f, f)
		v.manageLinks.click.Click()
		h.frame(nil)
		h.until("exported links", func() bool { return len(v.links.items) == 2 })
		if section != "folder-links" {
			v.links.items[0].click.Click()
			h.frame(nil)
		}
		if section == "folder-link-card" {
			var first image.Image
			h.until("folder sticker playback", func() bool {
				px := h.context().Dp(folderShareStickerSize)
				st := h.app.history.media.StatusFit(folderShareSticker, true, image.Pt(px, px), false)
				if st.Err != nil {
					t.Fatal(st.Err)
				}
				if first == nil {
					first = st.Frame
					return false
				}
				return st.Frame != nil && st.Frame != first
			})
		}
		if section == "folder-link-edit" || section == "folder-link-revoke" {
			v.links.editLink.click.Click()
			h.frame(nil)
		}
		if section == "folder-link-revoke" {
			v.links.revoke.click.Click()
			h.frame(nil)
		}
	case "folders-hover", "network-hover", "network-tab-hover", "storage-tab-hover", "data-auto-hover", "app-icon-hover", "integrations-hover":
		h.ready()
		var router input.Router
		frame := func() {
			settleBubble()
			gtx := h.context()
			gtx.Source = router.Source()
			h.draw(gtx)
			router.Frame(gtx.Ops)
		}
		frame()
		if section != "folders-hover" {
			target, key := &p.network.reset, "network.reset"
			switch section {
			case "data-auto-hover":
				target, key = &p.autoload.rows[model.AutoGroups].surface, "autoload.groups"
			case "app-icon-hover":
				target, key = &p.appIcon.tiles[1], "settings.app_icon_default"
			case "integrations-hover":
				target, key = &p.items[settingsBrowser].surface, "program.browser"
			case "network-tab-hover":
				target, key = &p.network.scopes.tabs[1], "usage.all"
			case "storage-tab-hover":
				target, key = &p.usage.scopes.tabs[1], "usage.all"
			}
			pos := center(semanticsOf(&router).control(t, semantic.Button, h.app.catalog().T(key)).Desc.Bounds)
			router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: pos})
			frame()
			frame()
			if !target.click.Hovered() {
				t.Fatalf("no hover on %s at %v", key, pos)
			}
			time.Sleep(300 * time.Millisecond)
			frame()
			win, err := headless.NewWindow(size.X, size.Y)
			if err != nil {
				t.Fatal(err)
			}
			defer win.Release()
			saveInfoFrame(t, win, &h.ops, size, out)
			return
		}
		f := h.store.Folders()[2]
		// The full-width navigation button exposes the row, including its handle.
		b := semanticsOf(&router).control(t, semantic.Button, f.Title).Desc.Bounds
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: layout.FPt(image.Pt(b.Min.X+10, (b.Min.Y+b.Max.Y)/2))})
		frame()
		if !p.folders.edits[f.ID].handleHover.Update(router.Source()) {
			t.Fatal("handle did not receive hover")
		}
	case "folders-empty":
		p.folders.store = emptyFolderList{p.folders.store}
	case "folder-create":
		p.folders.create.click.Click()
		h.frame(nil)
		p.folders.types.SetValues([]string{"folders.groups"})
	case "folder-edit", "folder-tag-colors", "folder-icons", "folder-peers", "folder-save":
		if section == "folder-tag-colors" {
			must(h.store.SetFolderTags(t.Context(), true))
			must(h.store.SetFolderColor(t.Context(), h.store.Folders()[1], 2))
		}
		f := h.store.Folders()[1]
		p.folders.edits[f.ID].click.Click()
		h.frame(nil)
		if section == "folder-save" {
			p.folders.name.editor.SetText("Work")
			p.folders.leaveDraft(h.context(), h.app.catalog(), nil)
			h.frame(nil)
		}
		if section == "folder-icons" {
			p.folders.chooseIcon.click.Click()
			h.frame(nil)
		}
		if section == "folder-peers" {
			p.folders.includePeers.click.Click()
			h.frame(nil)
			peer := &p.folders.peers
			peer.rows[2].click.Click()
			h.frame(nil)
			peer.rows[4].click.Click()
			h.frame(nil)
			peer.chips.chip(3).click.Click()
			peer.search.SetText("@GoN")
			h.frame(nil)
		}
	case "appearance":
		// The catalog is read, and the pack used is installed, as the
		// user installed it before.
		h.until("the catalog of emoji packs", func() bool { return !p.emojiView.reading })
		for _, pack := range p.emojiView.catalog {
			if pack.ID == "sprites" {
				must(p.emojiView.store.Install(context.Background(), p.emojiView.source, pack, nil))
				fonts := prefs.Global().Fonts
				fonts.EmojiPack = pack.ID
				must(prefs.SetFonts(fonts))
			}
		}
		// The settings read the packs installed again once a second.
		h.settle(1200 * time.Millisecond)
	case "shortcuts", "shortcut-record":
		h.until("the keys the desktop takes", func() bool { return !p.shortcuts.busy })
		if section == "shortcut-record" {
			// Pressing the taken key in the dialog that records one.
			s := p.shortcuts
			s.editing, s.candidate = "app.theme", &taken
			s.dialog.Open()
			h.until("the keys the desktop takes", func() bool { return !s.busy && s.report.Occupied[taken] })
		}
	case "chats", "wallpapers":
		if section == "wallpapers" {
			p.chats.gallery.open()
		}
		// The thumbnails are rendered in the background.
		for range 60 {
			h.frame(nil)
			time.Sleep(50 * time.Millisecond)
		}
	case "integrations", "integrations-browser":
		// The programs answer in the background.
		h.until("the browser's answer", func() bool { return p.browser.detected != nil && p.players.checked })
	case "integrations-players":
		h.until("the programs' answers", func() bool {
			return p.players.checked && p.decoders.program.detected != nil && p.players.programs[player.VLC].customAbout != nil && p.players.programs[player.MPV].customAbout != nil
		})
	}
	if strings.HasPrefix(section, "header-") {
		// The header over cards scrolled under it.
		h.frame(nil)
		p.list.Position.BeforeEnd, p.list.Position.Offset = true, 300
	}
	h.render(out)
}

// activePremium is an account that has Premium.
type activePremium struct{}

func (activePremium) Premium() model.Premium {
	return model.PremiumFromConfig(true, map[string]any{})
}

// plainPremium is an account without Premium.
type plainPremium struct{}

func (plainPremium) Premium() model.Premium {
	return model.PremiumFromConfig(false, map[string]any{"premium_purchase_blocked": false, "premium_bot_username": "PremiumBot"})
}
