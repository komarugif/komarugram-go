// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

func TestFolderTags(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", folderTags) }

func folderTags(t *testing.T) {
	h := newFolderMenuFixture(t, "list", image.Pt(1100, 760))
	a := h.app
	s := a.store.(*mockstore.Store)
	ctx := t.Context()
	tags := a.chats.tags
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SaveFolder(ctx, nil, model.Folder{ID: 8, Title: "Разработка", Included: []int64{3, 4}}))
	must(s.SetFolderTags(ctx, true))
	for id, color := range map[int64]int{1: 5, 2: 2, 3: 4, 8: 0} {
		for _, f := range s.Folders() {
			if f.ID == id {
				must(s.SetFolderColor(ctx, f, color))
				break
			}
		}
	}
	a.openSection(*h.gtx, folderSection(0, false))
	h.frame()
	h.frame()
	h.capture("folder-tags")
	got := tags.visible(nil, s.Folders(), 2)
	for _, tag := range got {
		if tag.folder.ID == 2 || tag.folder.ID == 0 {
			t.Fatal("showed current folder or All Chats")
		}
	}
	if len(got) != 3 || got[0].folder.ID != 1 || got[2].folder.ID != 8 || got[2].color != 0 {
		t.Fatalf("unexpected tag order or colors: %+v", got)
	}
	// The account loses its subscription. Its local choices remain independent.
	must(s.SetFolderTags(ctx, false))
	tags.premium = func() bool { return false }
	account := a.accountID()
	must(a.preferences.SetLocalPremiumOf(account, preferences.LocalPremium{FolderTags: true}))
	v := a.settings.folders
	f := s.Folders()[1]
	v.begin(*h.gtx, a.settings, &f, f)
	v.tags.buttons[7].click.Click()
	v.tags.update(*h.gtx, v, a.settings, a.catalog())
	if a.preferences.FolderColors(account)[f.ID] != 6 || s.Folders()[1].TagColor() != 5 {
		t.Fatal("local recolor changed server state")
	}
	if on, _ := s.FolderTagSnapshot(); on {
		t.Fatal("local switch enabled Telegram tags")
	}
	must(a.preferences.SetFolderColor(account, 8, -1))
	got = tags.visible(nil, s.Folders(), 0)
	if len(got) != 3 || got[0].color != 6 {
		t.Fatalf("local overrides: %+v", got)
	}
	must(a.preferences.SetLocalPremiumOf(account, preferences.LocalPremium{}))
	if got = tags.visible(nil, s.Folders(), 0); len(got) != 0 {
		t.Fatal("disabled local tags still visible")
	}
	must(s.DeleteFolder(ctx, f))
	must(tags.prune())
	if _, exists := a.preferences.FolderColors(account)[f.ID]; exists {
		t.Fatal("deleted folder retained its local color")
	}
}
