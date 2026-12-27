// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"testing"

	"gioui.org/io/pointer"

	"komarugram/internal/messenger/model"
)

func statsRecent(t *testing.T, h *columnHarness) *statsPage {
	t.Helper()
	d := h.a.stats
	d.open(h.a.history.chatShown())
	statsLoaded(t, h)
	p := d.page
	if len(p.rows.posts) != 10 {
		t.Fatal("first batch", len(p.rows.posts), p.rows.err)
	}
	p.list.ScrollTo(1 + len(p.charts))
	h.frames(3)
	return p
}

func statsPostLabel(h *columnHarness, row *statsPostRow) string {
	_, title := h.a.catalog().Preview(row.preview(), h.a.stats.chat.Title, true)
	return title
}

func postMenu(t *testing.T, h *columnHarness, title string) {
	t.Helper()
	at := center(semanticsOf(&h.router).node(t, title).Desc.Bounds)
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: at}, pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	h.frames(3)
	if !h.a.stats.menu.open {
		t.Fatal("missing row menu", title)
	}
}

func TestChannelStatsRecent(t *testing.T) {
	h := statsWindow(t, phoneSize)
	p := statsRecent(t, h)
	d := h.a.stats
	pos := p.list.Position
	title := statsPostLabel(h, p.rows.posts[0])
	postMenu(t, h, title)
	h.escape()
	if !d.shown() || d.menu.open {
		t.Fatal("Escape did not dismiss just the menu")
	}
	h.tap(title)
	statsLoaded(t, h)
	if d.previous != p || !d.page.postID.Story {
		t.Fatal("missing story page")
	}
	postMenu(t, h, title)
	h.escape()
	if d.previous != p || d.menu.open {
		t.Fatal("lost story")
	}
	h.tap(h.a.catalog().T("page.back"))
	if d.page != p || p.list.Position.First != pos.First || p.list.Position.Offset != pos.Offset {
		t.Fatal("lost list position")
	}
	p.list.ScrollTo(1 + len(p.charts) + p.tailCount() - 1)
	h.frames(2)
	h.tap(h.a.catalog().T("rich.show_more"))
	waitFor(t, "more posts", h.frame, func() bool { return p.rows.result == nil })
	if len(p.rows.posts) <= 10 || len(p.rows.posts) != len(p.data.Posts) {
		t.Fatal(len(p.rows.posts))
	}
}

func TestChannelStatsMessage(t *testing.T) {
	h := statsWindow(t, phoneSize)
	page := h.a.history
	var m model.Message
	for _, candidate := range page.messages {
		if slices.Contains(page.menuActions(candidate), actionStatistics) {
			m = candidate
			break
		}
	}
	if m.Key.MessageID <= 0 || messageActionIDs[actionStatistics] != "statistics" || messageActionIDs[actionJournalShow] != "journal_show" {
		t.Fatal("missing statistics in message menu")
	}
	for _, msg := range []model.Message{{Key: m.Key, Kind: model.MessageService}, {Key: m.Key, VersionOf: 1}, {Key: m.Key, Journal: &model.JournalEvent{}}, {Key: m.Key, Sending: true}} {
		if slices.Contains(page.menuActions(msg), actionStatistics) {
			t.Fatal("ineligible message")
		}
	}
	page.menuDo(h.context(), actionStatistics, m, h.a.catalog())
	d := h.a.stats
	statsLoaded(t, h)
	if d.previous != nil || d.page.postID.ID != int(m.Key.MessageID) {
		t.Fatal("wrong post")
	}
	p := d.page
	p.list.ScrollTo(1 + len(p.charts))
	waitFor(t, "next page", h.frame, func() bool { return len(p.rows.forwards) == 2 })
	if p.rows.next != "" {
		t.Fatal("did not end list")
	}
	h.escape()
	if d.shown() {
		t.Fatal("standalone page still open")
	}
}

func TestChannelStatsForwardOffsets(t *testing.T) {
	r := statsRows{seen: map[int64]bool{}, offsets: map[string]bool{"a": true}}
	for _, next := range []string{"b", "a"} {
		r.appendForwards(model.PublicForwards{Next: next, Rows: []model.PublicForward{{Chat: model.Chat{ID: 5}}}})
	}
	if r.next != "" || len(r.forwards) != 1 {
		t.Fatal(r.next, len(r.forwards))
	}
}

func renderStatsPosts(t *testing.T, h *columnHarness, save func(string)) {
	t.Helper()
	d := h.a.stats
	p := statsRecent(t, h)
	save("recent")
	title := statsPostLabel(h, p.rows.posts[1])
	hoverLabel(t, &h.router, title)
	save("recent-hover")
	postMenu(t, h, title)
	save("recent-menu")
	h.escape()
	for i, name := range []string{"story", "post", "video", "poll"} {
		row := p.rows.posts[i]
		h.tap(statsPostLabel(h, row))
		statsLoaded(t, h)
		if d.page.postID != row.post.StatsPostID {
			t.Fatalf("expected %s %v, got %v", name, row.post.StatsPostID, d.page.postID)
		}
		save(name)
		if name == "poll" {
			if len(d.page.charts) != 3 {
				t.Fatal("no poll votes")
			}
			d.page.list.ScrollTo(3)
			save("votes")
		}
		if name == "post" {
			d.page.list.ScrollTo(1 + len(d.page.charts))
			waitFor(t, "forwards", h.frame, func() bool { return len(d.page.rows.forwards) == 2 })
			save("forwards")
			hoverLabel(t, &h.router, h.a.catalog().ChatTitle(d.page.rows.forwards[0].forward.Chat))
			save("forwards-hover")
			d.page.rows.forwards = nil
			save("forwards-empty")
		}
		h.escape()
	}
	h.escape()
	history := h.a.history
	for _, m := range history.messages {
		if slices.Contains(history.menuActions(m), actionStatistics) {
			history.messageMenu.open = true
			history.messageMenu.id = m.Key.MessageID
			history.messageMenu.at = image.Pt(h.size.X/2, h.size.Y/2)
			save("message-menu")
			history.closeMenu()
			return
		}
	}
	t.Fatal("no eligible channel post")
}

func statsGroup(t *testing.T, h *columnHarness) *statsPage {
	t.Helper()
	h.a.open(chatPick{ID: 3})
	h.frames(3)
	if !slices.Contains(h.a.history.chatMenuActions(), chatMenuStatistics) {
		t.Fatal("no group statistics")
	}
	h.a.history.chatMenu.open = true
	h.frames(2)
	h.tap("Статистика")
	statsLoaded(t, h)
	return h.a.stats.page
}

func TestChannelStatsGroup(t *testing.T) {
	h := statsWindow(t, phoneSize)
	p := statsGroup(t, h)
	if p.data.Group == nil || len(p.charts) != 8 || len(p.rows.members) != 12 || !h.shows("Пишущие") {
		t.Fatal("incomplete group page")
	}
	r := p.rows.members[5]
	if got := r.description(h.a.catalog()); got != "5 удалений · 2 блокировки · 1 ограничение" {
		t.Fatal(got)
	}
	p.list.ScrollTo(1 + len(p.charts))
	h.frames(3)
	title := h.a.catalog().ChatTitle(p.rows.members[1].member.User)
	h.tap(title)
	if h.a.stats.shown() || !h.a.info.visible || h.a.info.chat.ID != p.rows.members[1].member.User.ID {
		t.Fatal("profile did not open")
	}
	var rows statsRows
	rows.groupRows(&model.GroupStats{TopAdmins: p.data.Group.TopAdmins})
	if len(rows.members) != 4 {
		t.Fatal("empty sections")
	}
}

func renderStatsGroup(t *testing.T, h *columnHarness, save func(string)) {
	t.Helper()
	p := statsGroup(t, h)
	save("group")
	for i, g := range p.graphs {
		p.list.ScrollTo(1 + i)
		save("group-" + g.Name)
	}
	p.list.ScrollTo(1 + len(p.charts))
	save("members")
	hoverLabel(t, &h.router, h.a.catalog().ChatTitle(p.rows.members[1].member.User))
	save("members-hover")
	p.list.ScrollTo(5 + len(p.charts))
	h.dark = true
	save("members-dark")
	h.dark = false
	h.escape()
}

func TestChannelStatsJump(t *testing.T) {
	h := statsWindow(t, phoneSize)
	p := statsRecent(t, h)
	row := p.rows.posts[1]
	d := h.a.stats
	var target model.MessageKey
	d.host.message = func(chat int64, id model.MessageID) { target = model.MessageKey{ChatID: chat, MessageID: id} }
	postMenu(t, h, statsPostLabel(h, row))
	h.tap(h.a.catalog().T("menu.go_to_message"))
	if d.shown() || target.ChatID != row.post.Message.Key.ChatID || target.MessageID != row.post.Message.Key.MessageID {
		t.Fatal("wrong message", target)
	}
}
