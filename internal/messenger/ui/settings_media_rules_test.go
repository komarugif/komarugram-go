// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"testing"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/settingrules"
)

// The rules are changed by the dialogs of their rows, and only when saved.
func TestMediaRules(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(640, 1400))
	h.show(settingsStorage)
	u := &h.app.settings.usage
	h.until("usage", func() bool { return u.snap != nil })
	h.frame(nil)
	v := &u.rules
	closed := func() bool { return !v.shown() && v.applying == nil && u.pending == nil }

	v.rows[model.RuleChannels].click.Click()
	h.frame(nil)
	v.radios.SetValue(int(model.KeepWeek))
	v.cancel.click.Click()
	h.until("cancelled", closed)
	if r := h.prefs.Global().MediaRules; r != (preferences.MediaRules{}) {
		t.Fatalf("cancelled, and changed: %+v", r)
	}
	v.rows[model.RuleChannels].click.Click()
	h.frame(nil)
	v.radios.SetValue(int(model.KeepWeek))
	v.save.click.Click()
	h.until("saved", closed)
	v.limit.click.Click()
	h.frame(nil)
	v.radios.SetValue(16)
	v.save.click.Click()
	h.until("limit saved", closed)
	if r := h.prefs.Global().MediaRules; r != (preferences.MediaRules{Channels: 7, MaxGB: 16}) {
		t.Fatalf("%+v", r)
	}
}

// A chat gets an age of its own from its page or from the list of the
// exceptions, for any chat of the account, and loses it the same way.
func TestMediaExceptions(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(640, 1400))
	h.show(settingsStorage)
	u := &h.app.settings.usage
	h.until("usage", func() bool { return u.snap != nil })
	h.frame(nil)
	v := &u.rules
	exceptions := func() (out []model.StorageException) {
		for _, a := range u.snap.Accounts {
			if a.ID == u.current {
				out = a.Exceptions
			}
		}
		return out
	}
	settled := func() bool { return v.applying == nil && u.pending == nil && !v.shown() }

	u.chatRows[0].click.Click()
	h.frame(nil)
	chat := *u.detail
	v.chat.click.Click()
	h.frame(nil)
	if v.radios.GetValue() != ruleAsType {
		t.Fatal("the chat has an age already")
	}
	v.radios.SetValue(int(model.KeepForever))
	v.save.click.Click()
	h.until("exception", func() bool { return settled() && len(exceptions()) == 1 })
	if e := exceptions()[0]; e.Chat != chat.ID || e.Keep != model.KeepForever {
		t.Fatalf("%+v", e)
	}
	if u.detail == nil || u.detail.ID != chat.ID {
		t.Fatal("the chat's page closed")
	}
	h.app.settings.backUsage()
	h.frame(nil)

	// Another chat, from the list.
	v.exceptions.click.Click()
	h.frame(nil)
	v.add.click.Click()
	h.frame(nil)
	h.frame(nil)
	at := slices.IndexFunc(v.pickable(), func(c model.Chat) bool { return c.ID != chat.ID && v.peers.rows[c.ID] != nil })
	if at < 0 {
		t.Fatal("no chats to pick")
	}
	picked := v.pickable()[at]
	v.peers.rows[picked.ID].click.Click()
	h.until("the picker", func() bool { return !v.picker.Shown() })
	if v.kind != ruleDialogChat || v.editing.chat.Chat != picked.ID {
		t.Fatalf("%+v", v.editing)
	}
	v.radios.SetValue(int(model.KeepDay))
	v.save.click.Click()
	h.until("second exception", func() bool { return settled() && len(exceptions()) == 2 })

	// And the first one back to the rule of its type.
	v.exceptions.click.Click()
	h.frame(nil)
	h.frame(nil)
	at = slices.IndexFunc(exceptions(), func(e model.StorageException) bool { return e.Chat == chat.ID })
	v.listed[at].click.Click()
	h.frame(nil)
	if v.radios.GetValue() != int(model.KeepForever) {
		t.Fatal("the dialog does not show the chat's age")
	}
	v.radios.SetValue(ruleAsType)
	v.save.click.Click()
	h.until("one exception", func() bool { return settled() && len(exceptions()) == 1 })
	if exceptions()[0].Chat != picked.ID {
		t.Fatal(exceptions())
	}
}

func TestLimitChoices(t *testing.T) {
	for _, test := range []struct {
		capacity int64
		current  int
		want     []int
	}{
		{0, 0, []int{0, 2, 5, 16, 32, -1}},
		{128 << 30, 0, []int{0, 2, 5, 16, 32, -1}},
		{16 << 30, 0, []int{0, 2, 5, -1}},
		{16 << 30, 32, []int{0, 2, 5, 32, -1}},
	} {
		if got := settingrules.LimitChoices(test.capacity, test.current); !slices.Equal(got, test.want) {
			t.Errorf("%d, %d: %v", test.capacity, test.current, got)
		}
	}
}
