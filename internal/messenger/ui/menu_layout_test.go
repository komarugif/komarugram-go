// SPDX-License-Identifier: Unlicense OR MIT
package ui

import (
	"image"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

func TestMenuSettingsDragAndHidePersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	prefs, err := preferences.OpenPath(path)
	if err != nil {
		t.Fatal(err)
	}
	catalog := menuCatalogs(localization.For("en"))[0]
	view := newMenuSettings(func() preferences.Menus { return prefs.Global().Menus }, prefs.SetMenus, func(localization.Catalog) []menuCatalog { return []menuCatalog{catalog} }, nil)
	var router input.Router
	now := time.Unix(1000, 0)
	frame := func() {
		settleBubble()
		gtx := layout.Context{Ops: new(op.Ops), Source: router.Source(), Now: now, Constraints: layout.Exact(image.Pt(500, 400)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
		view.Update(gtx, localization.For("en"))
		view.layoutCard(gtx, catalog, localization.For("en"))
		router.Frame(gtx.Ops)
		now = now.Add(16 * time.Millisecond)
	}
	frame()
	c := view.state(catalog.id)
	send := func(kind pointer.Kind, x, y int) {
		router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(float32(x), float32(y))})
		frame()
	}
	send(pointer.Press, 20, c.reorder.top+24)
	send(pointer.Move, 20, c.reorder.top+2*menuSettingsRowHeight+24)
	send(pointer.Release, 20, c.reorder.top+2*menuSettingsRowHeight+24)
	for range 20 {
		frame()
	}
	if got := prefs.Global().Menus[catalog.id].Order; !reflect.DeepEqual(got, []string{"search", "profile", "folders", "news", "saved", "wallet", "gift_market", "downloads", "journal", "settings", "theme", "ghost"}) {
		t.Fatalf("drag: %v", got)
	}
	send(pointer.Press, 476, c.reorder.top+2*menuSettingsRowHeight+24)
	send(pointer.Release, 476, c.reorder.top+2*menuSettingsRowHeight+24)
	frame()
	saved, err := preferences.OpenPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := saved.Global().Menus[catalog.id].Arrange(catalogIDs(catalog), false); !reflect.DeepEqual(got, []string{"search", "profile", "news", "saved", "wallet", "gift_market", "downloads", "journal", "settings", "theme", "ghost"}) {
		t.Fatalf("hidden: %v", got)
	}
	send(pointer.Press, 476, c.reorder.top+2*menuSettingsRowHeight+24)
	send(pointer.Release, 476, c.reorder.top+2*menuSettingsRowHeight+24)
	frame()
	if got := prefs.Global().Menus[catalog.id].Arrange(catalogIDs(catalog), false); !reflect.DeepEqual(got, []string{"search", "profile", "folders", "news", "saved", "wallet", "gift_market", "downloads", "journal", "settings", "theme", "ghost"}) {
		t.Fatalf("unhidden: %v", got)
	}
	// Cancel restores the previous order without saving a partial drag.
	send(pointer.Press, 20, c.reorder.top+24)
	send(pointer.Move, 20, c.reorder.top+120)
	send(pointer.Cancel, 20, c.reorder.top+120)
	if got := prefs.Global().Menus[catalog.id].Order; !reflect.DeepEqual(got, []string{"search", "profile", "folders", "news", "saved", "wallet", "gift_market", "downloads", "journal", "settings", "theme", "ghost"}) {
		t.Fatalf("cancel: %v", got)
	}
}

func TestMenuChoicesRespectContext(t *testing.T) {
	h := newMenuHarness(t, nil)
	choices := preferences.Menus{menuMessage: {Order: []string{"delete", "copy_link", "reply"}, Hidden: []string{"copy", "forward"}}, menuChatRow: {Order: []string{"read", "pin"}}, menuChatHeader: {Order: []string{"leave", "info"}, Hidden: []string{"search"}}, menuAttachment: {Order: []string{"tasks", "photo"}, Hidden: []string{"file"}}, "entity_date": {Order: []string{"calendar", "copy"}, Hidden: []string{"copy"}}}
	h.page.menus = func() preferences.Menus { return choices }
	h.store.noForwards = true
	actions := h.page.menuActions(h.page.messages[0])
	if slices.Contains(actions, actionForward) || slices.Contains(actions, actionCopyText) {
		t.Fatal(actions)
	}
	if got := h.page.chatMenuActions(); len(got) == 0 || got[0] != chatMenuInfo || slices.Contains(got, chatMenuLeave) || slices.Contains(got, chatMenuSearch) {
		t.Fatal(got)
	}
	h.page.composer.menus = h.page.menus
	if got := h.page.composer.attachmentOrder(); !reflect.DeepEqual(got, []int{2, 0}) {
		t.Fatal(got)
	}
	h.page.entityMenu.target = entityTarget{kind: "date", date: 1}
	if got := h.page.entityItems(localization.For("en")); len(got) != 1 || got[0].group != "calendar" {
		t.Fatal(got)
	}
}

func TestMenuRowMotionTracksAndSettles(t *testing.T) {
	gtx := heightContext(time.Unix(1000, 0))
	var row menuRowMotion
	if got := row.Position(gtx, 48, false); got != 48 {
		t.Fatal("initial position animated", got)
	}
	if got := row.Position(gtx, 0, false); got != 48 {
		t.Fatal("neighbor jumped", got)
	}
	gtx.Now = gtx.Now.Add(80 * time.Millisecond)
	mid := row.Position(gtx, 0, false)
	if mid <= 0 || mid >= 48 {
		t.Fatal("neighbor did not slide", mid)
	}
	if got := row.Position(gtx, 70, true); got != 70 {
		t.Fatal("grabbed row lagged behind pointer", got)
	}
	if got := row.Position(gtx, 96, false); got != 70 {
		t.Fatal("release jumped", got)
	}
	gtx.Now = gtx.Now.Add(time.Second)
	if got := row.Position(gtx, 96, false); got != 96 {
		t.Fatal("drop did not settle", got)
	}
	row.Position(gtx, 0, false)
	wdk.SetAnimationsEnabled(gtx, false)
	if got := row.Position(gtx, 0, false); got != 0 {
		t.Fatal("ignored reduced motion", got)
	}
	wdk.SetAnimationsEnabled(gtx, true)
	gtx.Constraints.Max.X += 20
	if got := row.Position(gtx, 48, false); got != 48 {
		t.Fatal("resize animated old geometry", got)
	}
}

// Moving a folder in Chat Folders used to be overridden by the menu order.
func TestNavigationFolderBlock(t *testing.T) {
	l := localization.For("en")
	prefs := preferences.Menus{
		menuSidebar: {Order: []string{"search", "folders", "settings"}},
	}
	catalog := menuCatalogs(l)[0]
	if got := catalogIDs(catalog); catalog.id != menuSidebar || !slices.Equal(got, []string{"folders", "search", "profile", "news", "saved", "wallet", "gift_market", "downloads", "journal", "settings", "theme", "ghost"}) {
		t.Fatalf("navigation choices for %q: %v", catalog.id, got)
	}
	slots := arrangeMenu(func() preferences.Menus { return prefs }, menuSidebar, navigationSlots(false, false, l), navigationID)
	for _, folders := range [][]model.Folder{
		{{ID: 4}, {}, {ID: 2}}, {{ID: 2}, {ID: 5}, {}, {ID: 4}}, {{}},
	} {
		rows := navigationEntries(slots, folders, nil, false, l)
		if len(rows) != len(slots)-1+len(folders) || navigationID(rows[0]) != "search" || navigationID(rows[1+len(folders)]) != "settings" {
			t.Fatalf("misplaced folder block for %v", folders)
		}
		for i, folder := range folders {
			want := folderSection(folder.ID, false)
			if got := rows[i+1].key; got.theme || got.section != want {
				t.Fatalf("row %d opens %v, want %v", i+1, got, want)
			}
		}
	}
}

// noNewsStore is the demo of an account Telegram gives no news feed, as one
// without Premium.
type noNewsStore struct{ *mockstore.Store }

func (noNewsStore) NewsAvailable() bool { return false }

// An account without the news feed used to have the sidebar in the default
// order, with the entries hidden shown and deaf to clicks.
func TestNavigationOrderWithoutNews(t *testing.T) {
	f := newFolderMenuFixture(t, "no-news", image.Pt(1150, 850))
	a := f.app
	a.store = noNewsStore{a.store.(*mockstore.Store)}
	if err := a.preferences.SetMenus(preferences.Menus{menuSidebar: {
		Order:  []string{"ghost", "folders", "news", "settings"},
		Hidden: []string{"search", "theme"},
	}}); err != nil {
		t.Fatal(err)
	}
	f.frame()
	ids := func(entries []drawerEntry) (out []string) {
		for _, e := range entries {
			if e.folder == nil {
				out = append(out, navigationID(e))
			}
		}
		return out
	}
	if navigationID(a.sidebar.shown[0]) != "ghost" {
		t.Fatalf("the sidebar starts with %q", navigationID(a.sidebar.shown[0]))
	}
	if got, want := ids(append(slices.Clone(a.sidebar.shown), a.sidebar.overflow...)), []string{"ghost", "settings", "profile", "saved", "wallet", "gift_market", "downloads"}; !slices.Equal(got, want) {
		t.Fatalf("the sidebar has %v, want %v", got, want)
	}
	f.click(a.catalog().T("nav.ghost"), pointer.ButtonPrimary)
	if !a.visibility().Ghost.On {
		t.Fatal("the entry moved up does not answer")
	}
}
