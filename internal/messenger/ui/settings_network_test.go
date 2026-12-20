// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"komarugram/internal/traffic"
)

func TestNetworkUsage(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{AccountID: "1"}, false, image.Pt(640, 1300))
	p := h.app.settings
	h.show(settingsData)
	p.items[settingsNetwork].click.Click()
	h.frame(nil)
	n := &p.network
	if p.section != settingsNetwork || n.scope != 0 {
		t.Fatal("expected current account")
	}
	current := n.meter.Snapshot("1", false)
	all := n.meter.Snapshot("", true)
	if current.Counts.Total().Received == 0 || all.Counts.Total().Received <= current.Counts.Total().Received {
		t.Fatal("missing account totals")
	}
	reset := func(button *surface) {
		t.Helper()
		n.reset.click.Click()
		h.frame(nil)
		if !n.dialog.Shown() {
			t.Fatal("missing confirmation")
		}
		button.click.Click()
		h.until("dismiss reset", func() bool { return !n.dialog.Shown() })
	}
	reset(&n.cancel)
	if n.meter.Snapshot("", true) != all {
		t.Fatal("cancel changed totals")
	}
	reset(&n.confirm)
	left := n.meter.Snapshot("", true)
	if n.meter.Snapshot("1", false).Counts != (traffic.Counts{}) || left.Shared != all.Shared || left.Counts.Total().Received != all.Counts.Total().Received-current.Counts.Total().Received {
		t.Fatal("wrong reset scope")
	}
	n.scopes.tabs[1].click.Click()
	h.frame(nil)
	reset(&n.confirm)
	if n.meter.Snapshot("", true).Counts != (traffic.Counts{}) {
		t.Fatal("all accounts still have traffic")
	}
	p.goBack(h.context())
	if p.section != settingsData {
		t.Fatal("lost parent page")
	}
}
