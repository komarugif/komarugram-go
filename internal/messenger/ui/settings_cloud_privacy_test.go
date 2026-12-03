// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"testing"

	"komarugram/internal/messenger/model"
)

func TestPrivacyExceptionIsSavedFromSettings(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(650, 760))
	p := h.app.settings
	p.items[settingsPrivacy].click.Click()
	h.frame(nil)
	if p.section != settingsPrivacy {
		t.Fatal("privacy settings did not open")
	}
	v := p.cloudPrivacy
	v.rows[0].click.Click()
	h.frame(nil)
	h.until("phone privacy", func() bool { return v.dialog != nil && v.dialog.loaded })
	d := v.dialog
	if d.key != model.PrivacyPhone || d.draft.Rule.Audience != model.PrivacyNobody || d.discovery.GetValue() != model.PrivacyContacts {
		t.Fatalf("incorrect phone rules: %+v", d.draft)
	}
	d.allow.click.Click()
	h.frame(nil)
	const groupID = 3
	h.until("group in exception picker", func() bool { return d.picker != nil && d.picker.rows[groupID] != nil })
	d.picker.rows[groupID].click.Click()
	h.frame(nil)
	d.picker.apply.click.Click()
	h.frame(nil)
	h.until("exception picker closed", func() bool { return d.picker == nil })
	before, err := h.store.ReadPrivacy(t.Context(), model.PrivacyPhone)
	if err != nil || len(before.Rule.Allow) != 0 {
		t.Fatalf("exception reached the store before Save: %+v, %v", before, err)
	}
	d.apply.click.Click()
	h.frame(nil)
	h.until("privacy dialog closed", func() bool { return v.dialog == nil })
	after, err := h.store.ReadPrivacy(t.Context(), model.PrivacyPhone)
	if err != nil || !slices.Equal(after.Rule.Allow, []int64{groupID}) {
		t.Fatalf("exception was not saved: %+v, %v", after, err)
	}
}
