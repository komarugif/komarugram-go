// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gio-mw/exp/powersave"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"

	"komarugram/internal/messenger/model"
)

// newsSettingsApp is the client on the demo's store with News open, and
// the input the feed's settings are driven with.
type newsSettingsApp struct {
	*walletApp
	router input.Router
}

func newNewsSettingsApp(t *testing.T) *newsSettingsApp {
	t.Helper()
	h := &newsSettingsApp{walletApp: newWalletApp(t, image.Pt(1280, 860))}
	a := h.app
	a.SetFocused(true)
	a.window.Motion.SetMode(powersave.ModeOff)
	a.openSection(h.context(), section{kind: sectionAll})
	h.frame()
	a.sidebar.buttons[drawerKey{section: section{kind: sectionNews}}].click.Click()
	h.frame()
	if a.section.kind != sectionNews {
		t.Fatalf("News click opened section %v", a.section)
	}
	waitFor(t, "recommended posts", h.frame, func() bool { return len(a.news.lists[model.NewsForYou].posts) > 0 })
	return h
}

func (h *newsSettingsApp) draw(gtx layout.Context) {
	settleBubble()
	gtx.Source = h.router.Source()
	h.app.window.Motion.Frame(gtx)
	h.app.Update(gtx)
	h.app.Layout(gtx)
	h.router.Frame(gtx.Ops)
}

func (h *newsSettingsApp) frame() { h.draw(h.context()) }

// click presses the control labeled label, the topmost button or switch
// of that name.
func (h *newsSettingsApp) click(label string) {
	h.t.Helper()
	h.frame()
	var found []input.SemanticNode
	for _, node := range semanticsOf(&h.router).labeled(label) {
		if !node.Desc.Bounds.Empty() && (node.Desc.Class == semantic.Button || node.Desc.Class == semantic.Switch || node.Desc.Class == semantic.CheckBox) {
			found = append(found, node)
		}
	}
	if len(found) == 0 {
		h.t.Fatalf("missing control %q", label)
	}
	at := center(found[0].Desc.Bounds)
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
	h.frame()
	h.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	h.frame()
}

// addNewsFolders saves folders of picked channels, the folders the
// settings offer as Added's sources; the demo's own take chats by kind.
func (h *newsSettingsApp) addNewsFolders(titles ...string) []model.Folder {
	h.t.Helper()
	var channels []int64
	for _, c := range h.app.folderDialogs() {
		if c.Kind == model.KindChannel {
			channels = append(channels, c.ID)
		}
	}
	if len(channels) == 0 {
		h.t.Fatal("the demo has no channels")
	}
	var folders []model.Folder
	for i, title := range titles {
		f := model.Folder{ID: int64(100 + i), Title: title, Included: channels[i%len(channels) : i%len(channels)+1]}
		if err := h.store.SaveFolder(context.Background(), nil, f); err != nil {
			h.t.Fatal(err)
		}
		folders = append(folders, f)
	}
	h.frame()
	return folders
}

// The tab the user picks is kept on Telegram and News opens on it; the
// Added feed's sources go as the settings close, and the feed loads
// again from them; the hidden channels are listed and brought back.
func TestNewsSettings(t *testing.T) {
	h := newNewsSettingsApp(t)
	a, p, l := h.app, &h.app.news, h.app.catalog()

	h.click(l.T("news.added"))
	if p.tab != model.NewsAdded {
		t.Fatal("the Added tab did not open")
	}
	if settings, _ := h.store.NewsSettings(); !settings.OpenAdded {
		t.Fatal("the tab picked was not kept")
	}
	waitFor(t, "the Added feed", h.frame, func() bool { return p.lists[model.NewsAdded].loaded })

	// A page made afresh opens where the user left it.
	fresh := newsPage{}
	fresh.restoreTab(a)
	if fresh.tab != model.NewsAdded {
		t.Fatal("News did not open on the tab kept")
	}

	p.openSettings(a)
	waitFor(t, "the hidden channels counted", h.frame, func() bool { return p.sources.hidden == 8 })
	h.click(l.T("news.include_archive"))
	if !p.sources.exclude || !p.sources.dirty {
		t.Fatal("the archive switch did not change the sources")
	}
	h.click(l.T("audio.close"))
	waitFor(t, "the sources saved", h.frame, func() bool {
		settings, _ := h.store.NewsSettings()
		return settings.ExcludeArchive && p.sources.saving == nil
	})
	waitFor(t, "the Added feed again", h.frame, func() bool { return p.lists[model.NewsAdded].loaded })

	// The hidden channels open over the settings, and Escape closes them
	// alone, bringing nothing back.
	p.openSettings(a)
	waitFor(t, "the hidden channels counted", h.frame, func() bool { return p.sources.hidden == 8 })
	d := &p.hidden
	h.click(l.T("news.hidden"))
	waitFor(t, "the hidden channels", h.frame, func() bool { return d.loaded && len(d.channels) == 8 })
	h.click(l.ChatTitle(d.channels[0]))
	h.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	waitFor(t, "the hidden channels closed", h.frame, func() bool { return !d.modal.Shown() })
	if !p.settings.Shown() {
		t.Fatal("Escape closed the settings under the hidden channels")
	}
	if p.sources.hidden != 8 {
		t.Fatal("a channel came back without Done")
	}

	// Every hidden channel shows checked; Done brings back those unchecked.
	h.click(l.T("news.hidden"))
	waitFor(t, "the hidden channels", h.frame, func() bool { return d.loaded && len(d.channels) == 8 })
	for _, c := range d.channels {
		if !d.selection[c.ID] {
			t.Fatalf("%s is hidden but not checked", c.Title)
		}
	}
	first := d.channels[0]
	h.click(l.ChatTitle(first))
	if d.selection[first.ID] {
		t.Fatal("the click did not uncheck the channel")
	}
	h.click(l.T("editor.done"))
	waitFor(t, "the channel shown again", h.frame, func() bool {
		page, err := h.store.HiddenNewsChannels(context.Background(), "", "", 0)
		return err == nil && page.Count == 7 && !slices.ContainsFunc(page.Channels, func(c model.Chat) bool { return c.ID == first.ID })
	})
	h.frame()
	if p.sources.hidden != 7 {
		t.Fatalf("the settings count %d hidden channels", p.sources.hidden)
	}
}

// All channels and the folders exclude each other: one folder alone can
// be picked and dropped, and the last one dropped is All channels again.
func TestNewsSourceFolders(t *testing.T) {
	h := newNewsSettingsApp(t)
	a, p, l := h.app, &h.app.news, h.app.catalog()
	folder := h.addNewsFolders("Новости")[0]
	// The chips are clicked once the settings stand still, opened anew
	// once the last ones have gone.
	open := func() {
		t.Helper()
		waitFor(t, "the settings closed", h.frame, func() bool { return !p.settings.Shown() })
		p.openSettings(a)
		waitFor(t, "the settings open", h.frame, p.settings.Entered)
	}
	saved := func(want []int64) {
		t.Helper()
		h.click(l.T("audio.close"))
		waitFor(t, "the sources saved", h.frame, func() bool {
			settings, _ := h.store.NewsSettings()
			return slices.Equal(settings.Folders, want) && p.sources.saving == nil
		})
	}

	open()
	if len(p.sources.offered) != 1 || len(p.sources.picked) != 0 {
		t.Fatalf("offered %d folders, %d picked", len(p.sources.offered), len(p.sources.picked))
	}
	h.click(folder.Title)
	saved([]int64{folder.ID})

	open()
	if !slices.Equal(p.sources.picked, []int64{folder.ID}) {
		t.Fatalf("the settings show %v picked", p.sources.picked)
	}
	h.click(folder.Title)
	if len(p.sources.picked) != 0 {
		t.Fatal("the folder stayed picked")
	}
	saved(nil)

	open()
	h.click(folder.Title)
	h.click(l.T("news.added_all"))
	if len(p.sources.picked) != 0 {
		t.Fatal("All channels left the folder picked")
	}
}

// NEWS_SETTINGS_PNG_DIR saves the feed's settings, with the pointer over
// the hidden channels' row, and the hidden channels, with it over a
// channel's button.
func TestRenderNewsSettings(t *testing.T) { rendering(t, newsSettingsRender) }

func newsSettingsRender(t *testing.T) {
	dir := os.Getenv("NEWS_SETTINGS_PNG_DIR")
	if dir == "" {
		t.Skip("set NEWS_SETTINGS_PNG_DIR to a directory")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir("../../..")
	h := newNewsSettingsApp(t)
	a, p, l := h.app, &h.app.news, h.app.catalog()
	settle := func() {
		for range 30 {
			h.frame()
		}
	}
	h.addNewsFolders("Новости", "Технологии")
	p.openSettings(a)
	waitFor(t, "the hidden channels counted", h.frame, func() bool { return p.sources.hidden > 0 })
	settle()
	h.render(filepath.Join(dir, "news-settings.png"), h.draw)
	hoverLabel(t, &h.router, l.T("news.hidden"))
	settle()
	h.render(filepath.Join(dir, "news-settings-hover.png"), h.draw)

	h.click(l.T("news.hidden"))
	waitFor(t, "the hidden channels", h.frame, func() bool { return p.hidden.loaded })
	settle()
	h.render(filepath.Join(dir, "news-hidden.png"), h.draw)
	// A row under the pointer, one unchecked: the picker's own hover.
	h.click(l.ChatTitle(p.hidden.channels[1]))
	hoverLabel(t, &h.router, l.ChatTitle(p.hidden.channels[0]))
	settle()
	h.render(filepath.Join(dir, "news-hidden-hover.png"), h.draw)
	p.hidden.search.SetText("мем")
	settle()
	h.render(filepath.Join(dir, "news-hidden-search.png"), h.draw)
}
