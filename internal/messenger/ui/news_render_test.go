// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"strings"
	"testing"

	"gio-mw/exp/powersave"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"

	"komarugram/internal/messenger/model"
)

// NEWS_PNG saves both tabs, the narrow page and its source channel.
func TestRenderNews(t *testing.T) {
	path := os.Getenv("NEWS_PNG")
	if path == "" {
		t.Skip("set NEWS_PNG to a file")
	}
	h := newWalletApp(t, image.Pt(1440, 900))
	a := h.app
	a.window.Motion.SetMode(powersave.ModeOff)
	var router input.Router
	draw := func(gtx layout.Context) {
		gtx.Source = router.Source()
		a.window.Motion.Frame(gtx)
		a.Update(gtx)
		a.Layout(gtx)
		router.Frame(gtx.Ops)
	}
	frame := func() { draw(h.context()) }
	click := func(title string) {
		t.Helper()
		frame()
		var matches []input.SemanticNode
		for _, node := range router.AppendSemantics(nil) {
			if (node.Desc.Label == title || node.Desc.Description == title) && !node.Desc.Bounds.Empty() {
				matches = append(matches, node)
			}
		}
		if len(matches) == 0 {
			t.Fatalf("missing control %q", title)
		}

		bounds := matches[0].Desc.Bounds
		for _, node := range matches {
			if node.Desc.Class == semantic.Button {
				bounds = node.Desc.Bounds
				break
			}
		}
		at := layout.FPt(bounds.Min.Add(bounds.Size().Div(2)))
		router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
		frame()
		router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
		frame()
	}
	a.openSection(h.context(), section{kind: sectionAll})
	frame()
	a.sidebar.buttons[drawerKey{section: section{kind: sectionNews}}].click.Click()
	frame()
	if a.section.kind != sectionNews {
		t.Fatalf("News click opened section %v", a.section)
	}
	p := &a.news
	waitFor(t, "recommended posts", frame, func() bool { return len(p.lists[model.NewsForYou].posts) > 0 })
	frame()
	post := p.lists[model.NewsForYou].posts[0]
	msg := post.messages[0]
	waitFor(t, "feed photo", frame, func() bool {
		return a.history.media.StatusFit(msg, false, image.Pt(780, 450), true).Frame != nil
	})
	h.render(path, draw)
	if len(post.messages) != 2 {
		t.Fatal("missing photo album")
	}
	hidden := post.member(h.context(), post.messages[1], a.catalog())
	click(a.catalog().T("format.spoiler"))
	if !hidden.cover.shown || a.section.kind != sectionNews {
		t.Fatal("media spoiler did not reveal in place")
	}
	h.render(strings.TrimSuffix(path, ".png")+"-revealed.png", draw)
	click(a.catalog().T("news.added"))
	waitFor(t, "added posts", frame, func() bool { return p.tab == model.NewsAdded && len(p.lists[p.tab].posts) > 0 })
	base := strings.TrimSuffix(path, ".png")
	h.render(base+"-added.png", draw)
	h.size = image.Pt(520, 760)
	h.render(base+"-narrow.png", draw)
	h.size.Y = 520
	v := &p.lists[p.tab]
	frame()
	v.list.ScrollBy(0.65)
	frame()
	position := v.list.Position
	if position.First == 0 && position.Offset == 0 {
		t.Fatal("expected a scrolled feed")
	}
	post = v.posts[min(position.First+1, len(v.posts)-1)]
	post.row.click.Click()
	// Inspect the reveal before the history saves its first visible row.
	// A post close to the end can have earlier posts on screen above it.
	gtx := h.context()
	gtx.Source = router.Source()
	a.window.Motion.Frame(gtx)
	a.Update(gtx)
	if a.selected != post.channel.ID || a.returnButton() == nil {
		t.Fatal("post did not open its channel with Back")
	}
	if viewport, ok := h.store.Viewport(post.channel.ID); !ok || viewport.AnchorMessageID != post.messages[0].Key.MessageID {
		t.Fatal("channel did not reveal the selected post")
	}
	a.Layout(gtx)
	router.Frame(gtx.Ops)
	h.render(base+"-channel.png", draw)
	click(a.catalog().T("settings.back"))
	frame()
	if a.section.kind != sectionNews || p.tab != model.NewsAdded || v.list.Position.First != position.First || v.list.Position.Offset != position.Offset {
		t.Fatal("Back lost the feed position")
	}
	a.openSection(h.context(), section{kind: sectionAll})
	frame()
	a.drawer.open(a.overlay, a.layoutDrawer)
	frame()
	news := drawerKey{section: section{kind: sectionNews}}
	if !a.drawer.isOpen() || a.drawer.rows[news] == nil {
		t.Fatal("missing News in compact drawer")
	}
	a.drawer.rows[news].click.Click()
	frame()
	if a.section.kind != sectionNews || a.drawer.isOpen() {
		t.Fatal("selecting News in the drawer did not open the feed and close the drawer")
	}
	h.size = image.Pt(1440, 900)
	frame()
	menu := func() {
		t.Helper()
		p.more.click.Click()
		frame()
		if !p.menuOpen {
			t.Fatal("news menu did not open")
		}
	}
	menu()
	h.render(base+"-menu.png", draw)
	p.searchItem.click.Click()
	frame()
	if !p.searching {
		t.Fatal("search did not replace the tabs")
	}
	p.field.SetText("Байкал")
	waitFor(t, "search results", frame, func() bool { return len(p.results.posts) == 1 })
	if p.results.posts[0].channel.ID != 13 || len(p.results.posts[0].messages) != 2 || p.results.more {
		t.Fatal("unexpected news search results")
	}
	h.render(base+"-search.png", draw)
	click(a.catalog().T("chat_search.close"))
	if p.searching || p.tab != model.NewsAdded {
		t.Fatal("closing search lost the active feed")
	}
	menu()
	click(a.catalog().T("news.interests"))
	waitFor(t, "interest choices", frame, func() bool { return len(p.interests.choices) > 0 })
	frame()
	choice := &p.interests.choices[1]
	click(choice.Title)
	if !choice.selected {
		t.Fatal("interest chip did not toggle")
	}
	h.render(base+"-interests.png", draw)
	click(a.catalog().T("audio.close"))
	waitFor(t, "saved interests", frame, func() bool { return !p.interests.modal.Shown() && p.interests.result == nil })
	stored, err := h.store.NewsInterests(t.Context())
	if err != nil || len(stored.Selected) != 1 || stored.Selected[0] != choice.ID {
		t.Fatalf("saved interests %v, %v", stored.Selected, err)
	}
	click(a.catalog().T("news.for_you"))
	waitFor(t, "updated recommendations", frame, func() bool { return len(p.lists[model.NewsForYou].posts) > 0 })
	post = p.lists[model.NewsForYou].posts[0]
	if post.channel.ID != int64(choice.ID) {
		t.Fatal("recommendations did not refresh after saving")
	}
	m := post.discussion()
	if m == nil || len(m.Commenters) == 0 {
		t.Fatal("missing demo discussion")
	}
	click(a.catalog().Count("comments.open", m.Comments, nil))
	if a.thread == nil || a.thread.from != post.channel.ID {
		t.Fatal("comments bar did not open the post discussion")
	}

}

// An album split across responses keeps its card. Group IDs and message IDs
// are scoped to a channel, and recommendations can repeat across requests.
func TestNewsAlbumsAcrossPages(t *testing.T) {
	channels := map[int64]model.Chat{1: {ID: 1, Kind: model.KindChannel}, 2: {ID: 2, Kind: model.KindChannel}}
	part := func(channel int64, id model.MessageID) model.Message {
		return model.Message{Key: model.MessageKey{ChatID: channel, MessageID: id}, GroupedID: 100}
	}
	var v newsList
	first := model.NewsBatch{Channels: channels, Messages: []model.Message{part(1, 21), part(2, 21)}, More: true}
	second := model.NewsBatch{Channels: channels, Messages: []model.Message{part(1, 21), part(1, 20)}, More: true}
	v.appendBatch(first, model.NewsForYou)
	v.appendBatch(second, model.NewsForYou)
	if len(v.posts) != 2 || len(v.posts[0].messages) != 2 || len(v.posts[1].messages) != 1 || v.posts[0].messages[0].Key.MessageID != 20 || !v.more {
		t.Fatal("overlapping pages split or merged unrelated albums")
	}
	v.appendBatch(second, model.NewsForYou)
	if v.more {
		t.Fatal("a repeated recommendation batch offered another page")
	}
}
