// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// The demo starts on the rendering clock. Its last-seen timestamps must
// have the same origin as the column harness's frame times.
type memberClockStore struct {
	*mockstore.Store
	shift time.Duration
}

func (h *columnHarness) useMemberClock() {
	h.a.info.source = memberClockStore{h.a.store.(*mockstore.Store), h.now.Sub(time.Now())}
}

func (s memberClockStore) Presence(id int64) (model.Presence, bool) {
	p, ok := s.Store.Presence(id)
	if p.Seen == model.SeenAt {
		p.At = p.At.Add(s.shift)
	}
	return p, ok
}

type rosterPresence struct{ at time.Time }

func (s rosterPresence) Presence(id int64) (model.Presence, bool) {
	return model.Presence{Seen: model.SeenAt, At: s.at}, true
}
func (rosterPresence) RefreshPresence(int64) { panic("a list row requested another user") }

func TestMemberRowPresence(t *testing.T) {
	l := localization.For("en")
	gtx := layout.Context{Now: time.Unix(1000, 0), Ops: new(op.Ops), Values: map[string]any{}}
	source := rosterPresence{gtx.Now.Add(time.Minute)}
	c := model.Chat{ID: 5, Kind: model.KindUser}
	check := func(want string, online bool) {
		t.Helper()
		if got, active := cachedPresenceLine(gtx, source, c, false, l); got != want || active != online {
			t.Fatal(got, active)
		}
	}
	check(l.T("status.user_online"), true)
	gtx.Now = source.at.Add(2 * time.Minute)
	check("last seen 2 minutes ago", false)
	c.Kind = model.KindBot
	check(l.T("status.bot"), false)
	c.Kind = model.KindUser
	withCalm(gtx, preferences.Calm{On: true})
	check(l.T("status.recently"), false)
}

// The trailing control is inside the row highlight, but tapping it must
// never open the person's profile or the permissions editor underneath.
func TestMemberRowActions(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	p := m.people(model.Subscribers)
	waitFor(t, "subscribers", h.frame, func() bool { return p.job == nil })
	h.click(h.a.catalog().T("manage.kick"), 0)
	waitFor(t, "remove confirmation", h.frame, m.question.Entered)
	if m.info.manage != m || m.top() != p.manageSection {
		t.Fatal("remove opened a profile")
	}
	h = newColumnHarness(t, phoneSize)
	m = h.manageGroup()
	p = m.people(model.Subscribers)
	waitFor(t, "members", h.frame, func() bool { return p.job == nil })
	h.click(h.a.catalog().T("manage.menu"), 2)
	if !m.menu.open || m.top() != p.manageSection {
		t.Fatal("menu click reached row")
	}
}
