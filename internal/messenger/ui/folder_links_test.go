// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"gioui.org/io/input"

	"komarugram/internal/messenger/model"
)

func TestFolderLinkEditor(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(700, 850))
	h.show(settingsFolders)
	p := h.app.settings
	v := p.folders
	v.begin(h.context(), p, nil, model.Folder{Title: "Team", Included: []int64{3, 4, 2}})
	v.manageLinks.click.Click()
	h.frame(nil)
	d := &v.links
	wait := func() { t.Helper(); h.until("folder links RPC", func() bool { return d.pending == nil }); h.frame(nil) }
	wait()
	if v.base == nil || len(d.data.Peers) != 3 {
		t.Fatalf("save before export: %+v %v", v.base, d.loadErr)
	}
	d.create.click.Click()
	h.frame(nil)
	if !d.picker.selection[3] || !d.picker.selection[4] || d.picker.selection[2] {
		t.Fatalf("initial selection: %v", d.picker.selection)
	}
	d.name.editor.SetText("Channel")
	d.picker.rows[3].click.Click()
	h.frame(nil)
	d.save.click.Click()
	h.frame(nil)
	wait()
	if !v.working.Shared || d.page != linkCard || d.current == nil || d.current.URL == "" || len(d.current.Peers) != 1 || d.current.Peers[0] != 4 {
		t.Fatalf("first export: %+v", d.current)
	}
	var router input.Router
	gtx := h.context()
	gtx.Source = router.Source()
	d.copy.click.Click()
	h.draw(gtx)
	router.Frame(gtx.Ops)
	if _, copied, ok := router.WriteClipboard(); !ok || string(copied) != d.current.URL {
		t.Fatalf("copied %q, want %q", copied, d.current.URL)
	}
	before := len(h.store.History(2).Messages)
	d.shareLink.click.Click()
	h.frame(nil)
	h.frame(nil)
	d.recipients.rows[2].click.Click()
	h.frame(nil)
	if !d.recipients.confirming || len(h.store.History(2).Messages) != before {
		t.Fatal("choosing a recipient must wait for confirmation")
	}
	d.recipients.confirm.click.Click()
	h.frame(nil)
	h.until("share delivered", func() bool { return !d.recipients.modal.Shown() })
	messages := h.store.History(2).Messages
	if len(messages) != before+1 || messages[len(messages)-1].Text != d.current.URL {
		t.Fatal("share did not deliver the selected link")
	}
	d.back.click.Click()
	h.frame(nil)
	d.create.click.Click()
	h.frame(nil)
	d.name.editor.SetText("Group")
	d.picker.rows[4].click.Click()
	h.frame(nil)
	d.save.click.Click()
	h.frame(nil)
	wait()
	second := *d.current
	d.editLink.click.Click()
	h.frame(nil)
	d.revoke.click.Click()
	h.frame(nil)
	d.back.click.Click()
	h.frame(nil)
	if len(d.data.Links) != 2 || d.page != linkForm {
		t.Fatal("revoke cancellation removed a link")
	}
	d.back.click.Click()
	h.frame(nil)
	d.back.click.Click()
	h.frame(nil)
	d.items[0].click.Click()
	h.frame(nil)
	d.editLink.click.Click()
	h.frame(nil)
	d.revoke.click.Click()
	h.frame(nil)
	d.confirm.click.Click()
	h.frame(nil)
	wait()
	if len(d.data.Links) != 1 || d.data.Links[0].URL != second.URL || d.data.Links[0].Title != "Group" {
		t.Fatalf("remaining links: %+v", d.data.Links)
	}
}
