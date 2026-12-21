// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"testing"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func TestSharedFolderFlows(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", sharedFolderFlows) }

func sharedFolderFlows(t *testing.T) {
	fixture := newFolderMenuFixture(t, "folder", image.Pt(1080, 800))
	a, frame := fixture.app, fixture.frame
	s := a.store.(*mockstore.Store)
	f := model.Folder{ID: 9, Title: "Дизайн", Included: []int64{3, 4}}
	ctx := t.Context()
	if err := s.SaveFolder(ctx, nil, f); err != nil {
		t.Fatal(err)
	}
	link, err := s.SaveFolderLink(ctx, f, nil, model.FolderLink{Title: "Studio", Peers: []int64{4}})
	if err != nil {
		t.Fatal(err)
	}
	f = s.Folders()[len(s.Folders())-1]
	if err = s.RevokeFolderLink(ctx, f, link.URL); err != nil {
		t.Fatal(err)
	}
	f = s.Folders()[len(s.Folders())-1]
	a.openSection(*fixture.gtx, folderSection(f.ID, false))
	v := &a.sharedFolders
	wait := func(what string, done func() bool) { t.Helper(); waitFor(t, what, frame, done); frame() }
	wait("shared folder offer", func() bool { return len(v.offer) > 0 })
	fixture.capture("shared-folder-banner")
	v.banner.click.Click()
	frame()
	frame()
	d := &v.dialog
	if len(d.picker.selection) != 2 {
		t.Fatalf("selection: %v", d.picker.selection)
	}
	fixture.capture("shared-folder-update")
	d.cancel.click.Click()
	frame()
	wait("close preview", func() bool { return !d.modal.Shown() })
	if len(v.offer) != 2 {
		t.Fatal("cancel dismissed offer")
	}
	v.banner.click.Click()
	frame()
	frame()
	d.picker.rows[13].click.Click()
	frame()
	d.accept.click.Click()
	frame()
	wait("join selected", func() bool { return !d.modal.Shown() })
	f = s.Folders()[len(s.Folders())-1]
	if !slices.Contains(f.Included, int64(8)) || slices.Contains(f.Included, int64(13)) {
		t.Fatalf("imported peers %v", f.Included)
	}
	before := s.Chats()
	a.folderMenu.show(f, false, a.catalog())
	a.folderMenu.remove.click.Click()
	frame()
	wait("leave suggestions", func() bool { return d.modal.Shown() && d.pending == nil })
	if len(d.picker.selection) == 0 {
		t.Fatal("missing leave suggestions")
	}
	fixture.capture("shared-folder-remove")
	d.toggle.click.Click()
	frame()
	fixture.capture("shared-folder-remove-empty")
	d.toggle.click.Click()
	frame()
	d.keep.click.Click()
	frame()
	wait("remove folder", func() bool { return !d.modal.Shown() })
	if slices.Contains(model.FolderIDs(s.Folders()), f.ID) || !slices.EqualFunc(before, s.Chats(), func(a, b model.Chat) bool { return a.ID == b.ID }) {
		t.Fatal("keeping chats changed membership")
	}
}
