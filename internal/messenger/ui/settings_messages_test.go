// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"
)

// Messages go only once the plan was shown and confirmed; Cancel before that,
// and Back, leave them, and there is nothing to confirm the second time.
func TestClearMessagesDialog(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(640, 3000))
	h.show(settingsStorage)
	p := h.app.settings
	u := &p.usage
	h.until("usage", func() bool { return u.snap != nil })
	h.frame(nil)
	v := &u.messages
	closed := func() bool { return !v.dialog.Shown() && u.pending == nil }
	messages := func() int64 { return u.snap.Accounts[0].Messages }
	before := messages()
	ask := func() {
		t.Helper()
		v.row.click.Click()
		h.frame(nil)
		v.keep.SetValue(0)
		v.next.click.Click()
		h.until("the plan", func() bool { return v.plan.Run != nil })
	}
	ask()
	v.cancel.click.Click()
	h.until("cancelled", closed)
	ask()
	p.goBack(h.context())
	h.until("closed by Back", closed)
	if messages() != before || p.section != settingsStorage {
		t.Fatal("cleared without being confirmed")
	}
	ask()
	v.confirm.click.Click()
	h.until("cleared", closed)
	if messages() >= before {
		t.Fatal("nothing was cleared")
	}
	ask()
	if v.plan.Clear.Count != 0 {
		t.Fatalf("%d messages to clear again", v.plan.Clear.Count)
	}
}
