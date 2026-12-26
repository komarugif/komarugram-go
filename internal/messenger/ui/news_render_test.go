// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gio-mw/exp/powersave"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"

	"komarugram/internal/messenger/model"
)

// NEWS_PNG saves both tabs, the narrow page and its source channel.
func TestRenderNews(t *testing.T) { rendering(t, newsRender) }

func newsRender(t *testing.T) {
	path := os.Getenv("NEWS_PNG")
	if path == "" {
		t.Skip("set NEWS_PNG to a file")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir("../../..")
	h := newWalletApp(t, image.Pt(1440, 900))
	a := h.app
	a.SetFocused(true)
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
		for _, node := range semanticsOf(&router).labeled(title) {
			if !node.Desc.Bounds.Empty() {
				matches = append(matches, node)
			}
		}
		if len(matches) == 0 {
			t.Fatalf("missing control %q", title)
		}

		bounds := matches[0].Desc.Bounds
		for _, node := range slices.Backward(matches) {
			if node.Desc.Class == semantic.Button || node.Desc.Class == semantic.Switch {
				bounds = node.Desc.Bounds
				break
			}
		}
		at := center(bounds)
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
	if thumbs := post.indexLine.made.Thumbs; len(thumbs) != 2 || !thumbs[1].Spoiler {
		t.Fatalf("compact album preview lost its thumbnails or spoiler: %+v", thumbs)
	}
	post.messages[0].ReplyToMessageID = 1
	post.messages[0].ReplyQuote = strings.Repeat("Длинная цитата из сообщения канала. ", 12)
	h.render(strings.TrimSuffix(path, ".png")+"-reply.png", draw)
	post.messages[0] = msg
	if len(post.messages) != 2 {
		t.Fatal("missing photo album")
	}
	hidden := post.member(h.context(), post.messages[1], a.catalog())
	click(a.catalog().T("format.spoiler"))
	if !hidden.row.mediaRevealed || a.section.kind != sectionNews {
		t.Fatal("media spoiler did not reveal in place")
	}
	h.render(strings.TrimSuffix(path, ".png")+"-revealed.png", draw)
	hidden.row.media.Click()
	frame()
	if !a.viewer.open || a.viewer.chat != post.channel.ID || a.viewer.current != post.messages[1].Key.MessageID || a.section.kind != sectionNews {
		t.Fatal("clicking the revealed album tile did not open the correct photo in place")
	}
	a.viewer.Close()
	frame()
	a.history.activateRun(h.context(), hidden.row, model.TextRun{Action: "hashtag", Value: "#Байкал"})
	waitFor(t, "hashtag search", frame, func() bool { return p.results.loaded })
	if !p.searching || p.field.Text() != "#Байкал" || p.query != "#Байкал" || p.currentList() != &p.results {
		t.Fatal("hashtag did not search the feed")
	}
	click(a.catalog().T("chat_search.close"))
	if p.currentList().posts[0] != post {
		t.Fatal("closing hashtag search lost the feed")
	}

	// Scroll with the pointer in the empty margin at the far right.
	h.size.Y = 470
	frame()
	vForYou := p.currentList()
	before := vForYou.list.Position
	router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: layout.FPt(image.Pt(h.size.X-8, 260)), Scroll: layout.FPt(image.Pt(0, 120))})
	frame()
	if after := vForYou.list.Position; after.First == before.First && after.Offset == before.Offset {
		t.Fatal("scroll in the feed margin had no effect")
	}
	vForYou.list.ScrollTo(0)
	h.size.Y = 900
	frame()
	choiceEmoji := model.Reaction{Emoji: "👍", Count: 3}
	post.messages[0].Reactions = []model.Reaction{choiceEmoji}
	a.window.Motion.SetMode(powersave.ModeOn)
	collapsed := post.height
	click(a.catalog().T("news.reactions"))
	row := post.member(h.context(), post.messages[0], a.catalog()).row
	if p.actionPost != nil || !post.reactionsOpen || len(row.chips) != 1 {
		t.Fatal("reaction button did not expand the post's inline chips")
	}
	expanded := post.resize.target
	if expanded <= collapsed || post.height >= expanded {
		t.Fatalf("opening reactions jumped to the final height: %d → %d → %d", collapsed, post.height, expanded)
	}
	h.now = h.now.Add(heightDuration / 6)
	h.render(strings.TrimSuffix(path, ".png")+"-reactions-opening.png", draw)
	if post.height <= collapsed || post.height >= expanded {
		t.Fatalf("missing intermediate post height: %d", post.height)
	}
	h.now = h.now.Add(heightDuration)
	h.render(strings.TrimSuffix(path, ".png")+"-reactions.png", draw)
	row.reactions[0].click.Click()
	waitFor(t, "chosen feed reaction", frame, func() bool {
		for _, r := range post.messages[0].Reactions {
			if r.Same(choiceEmoji) && r.Chosen {
				return true
			}
		}
		return false
	})
	click(a.catalog().T("news.reactions"))
	if post.reactionsOpen || post.height <= collapsed || post.resize.target != collapsed {
		t.Fatal("second click did not animate the panel closed")
	}
	a.window.Motion.SetMode(powersave.ModeOff)
	frame()
	if post.height != collapsed {
		t.Fatal("reduced motion did not settle the post immediately")
	}
	if err := a.preferences.SetNewsOptions(true, false, false); err != nil {
		t.Fatal(err)
	}
	frame()
	click(a.catalog().T("news.reactions"))
	if post.reactionsOpen || !p.showReactionsUnder || p.actionPost != nil {
		t.Fatal("reaction button changed the always-visible panel")
	}
	if err := a.preferences.SetNewsOptions(false, false, false); err != nil {
		t.Fatal(err)
	}
	click(a.catalog().T("menu.forward"))
	if f := &a.history.forwarding; !f.modal.Shown() || f.from != post.channel.ID || len(f.ids) != len(post.messages) {
		t.Fatal("forward picker lost the source album")
	}
	target := model.Chat{ID: 2, Kind: model.KindUser}
	a.history.forwarding.chosen = []model.Chat{target}
	a.history.forward()
	waitFor(t, "album forwarded", frame, func() bool { return !a.history.forwarding.modal.Shown() })
	history := h.store.History(target.ID)
	copies := history.Messages[len(history.Messages)-len(post.messages):]
	for i, copy := range copies {
		if copy.ForwardFromID != post.channel.ID || copy.ForwardPostID != post.messages[i].Key.MessageID || copy.GroupedID == 0 || copy.GroupedID != copies[0].GroupedID {
			t.Fatal("forwarded album lost its source or grouping")
		}
	}
	frame()
	click(a.catalog().T("news.added"))
	waitFor(t, "added posts", frame, func() bool { return p.tab == model.NewsAdded && len(p.lists[p.tab].posts) > 0 })
	base := strings.TrimSuffix(path, ".png")
	h.render(base+"-added.png", draw)
	added := p.currentList()
	last := len(added.posts) - 1
	targetPost := added.posts[last]
	click(targetPost.channel.Title + " · " + targetPost.indexCaption(a.catalog()))
	if a.section.kind != sectionNews || added.list.Position.First != last {
		t.Fatalf("index click did not reveal the final post: got %d, want %d", added.list.Position.First, last)
	}
	h.render(base+"-index.png", draw)
	h.size.Y = 300
	added.list.ScrollTo(0)
	frame()
	frame()
	if added.index.Position.First != 0 {
		t.Fatal("index did not follow the expanded feed back to the top")
	}
	added.list.ScrollTo(last)
	frame()
	frame()
	pos := added.index.Position
	if pos.First == 0 || last < pos.First || last >= pos.First+pos.Count || added.indexActive != targetPost {
		t.Fatalf("index did not reveal the active post: row %d, position %+v", last, pos)
	}
	h.size.Y = 900
	frame()
	// News and chats share the same splitter request, including its avatar-only width.
	request := a.listRequest
	a.listRequest = listNarrowWidth
	frame()
	click(added.posts[0].channel.Title + " · " + added.posts[0].indexCaption(a.catalog()))
	if added.list.Position.First != 0 || !p.indexShown {
		t.Fatal("collapsed index failed to navigate back to the first post")
	}
	h.size.X = h.context().Dp(pageMinWidth)
	frame()
	if p.indexShown || a.section.kind != sectionNews {
		t.Fatal("index crowded the expanded feed on a narrow window")
	}
	a.listRequest, h.size.X = request, 1440
	frame()
	for i, post := range p.currentList().posts {
		m := post.messages[0]
		if m.Kind != model.MessageGIF && m.Kind != model.MessageSticker {
			continue
		}
		p.currentList().list.ScrollTo(i)
		frame()
		member := post.members[m.Key.MessageID]
		if member == nil {
			t.Fatal("animated feed media was not laid out")
		}
		name := "sticker"
		if m.Kind == model.MessageGIF {
			name = "gif"
		}
		func() { // the sticker, then the GIF: rendering's bubble takes no subtest
			a.window.Motion.SetMode(powersave.ModeOn)
			defer a.window.Motion.SetMode(powersave.ModeOff)
			size := image.Pt(180, 160)
			var first []byte

			waitFor(t, "two distinct "+name+" frames", func() {}, func() bool {
				gtx := h.context()
				gtx.Now = time.Now()
				gtx.Source = router.Source()
				gtx.Constraints = layout.Exact(size)
				a.window.Motion.Frame(gtx)
				a.images.BeginFrame()
				defer a.images.EndFrame()
				defer mediaFrame(gtx, a.history.media)()
				member.tile(gtx, a, m, size)
				if st := a.history.media.StatusFit(m, false, size, false); st.Err != nil {
					t.Fatal(st.Err)
				} else if st.Frame == nil {
					return false
				}
				im, err := renderSnapshot(gtx.Ops, size)
				if err != nil {
					t.Fatal(err)
				}

				if first == nil {
					first = bytes.Clone(im.Pix)
					return false
				}
				return !bytes.Equal(first, im.Pix)
			})
			h.render(base+"-"+name+".png", draw)
			if m.Kind == model.MessageSticker {
				target := &member.row.media
				if m.Media.StickerSet != nil {
					target = &member.row.sticker.click
				}
				target.Click()
				frame()
				if !p.preview.active || p.preview.item.Media.Key != m.Key || a.section.kind != sectionNews {
					t.Fatal("sticker did not open its in-place preview")
				}
				h.render(base+"-sticker-preview.png", draw)
				router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: layout.FPt(h.size.Div(2))})
				frame()
				router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: layout.FPt(h.size.Div(2))})
				frame()
				if p.preview.active {
					t.Fatal("sticker preview did not dismiss")
				}
			}
		}()
	}
	p.currentList().list.ScrollTo(0)
	frame()
	h.size = image.Pt(520, 760)
	h.render(base+"-narrow.png", draw)
	h.size.Y = 520
	v := &p.lists[p.tab]
	frame()
	v.list.List.ScrollBy(0.65)
	frame()
	position := v.list.Position
	if position.First == 0 && position.Offset == 0 {
		t.Fatal("expected a scrolled feed")
	}
	post = v.posts[min(position.First+1, len(v.posts)-1)]
	post.title.click.Click()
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
	h.size = image.Pt(1920, 900)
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
	if post.visibleActions != 0 {
		t.Fatal("short card should group actions in More")
	}
	click(a.catalog().T("nav.more") + " · " + post.channel.Title)
	if p.actionPost != post {
		t.Fatal("short card overflow did not open")
	}
	h.render(base+"-overflow.png", draw)
	click(a.catalog().Count("comments.open", m.Comments, nil))
	if a.thread == nil || a.thread.from != post.channel.ID {
		t.Fatalf("comment action did not open channel %d discussion: thread=%+v selected=%d visible=%d", post.channel.ID, a.thread, a.selected, post.visibleActions)
	}
	if a.section.kind != sectionNews || !p.panelOpen {
		t.Fatal("wide layout left the feed")
	}
	h.render(base+"-comments.png", draw)
	classic := a.comments.classic
	a.comments.classic = func() bool { return true }
	h.render(base+"-comments-classic.png", draw)
	a.comments.classic = classic
	v = p.currentList()
	if v.list.Position.Count < 2 || v.posts[1].discussion() == nil {
		t.Fatal("expected two visible discussions")
	}
	another := v.posts[1]
	another.comments.click.Click()
	frame()
	if !p.panelOpen || p.sidePost != another || a.thread == nil || a.thread.from != another.channel.ID {
		t.Fatal("clicking another visible post failed to switch discussions")
	}
	post.comments.click.Click()
	frame()
	if p.follow || p.showReactionsUnder {
		t.Fatal("feed options must be off by default")
	}
	v.list.ScrollTo(1)
	frame()
	if p.sidePost != post {
		t.Fatal("scroll changed the pinned discussion")
	}
	for _, msg := range a.comments.messages {
		if msg.Key.MessageID == a.comments.threadRoot {
			t.Fatal("root post displayed above feed comments")
		}
	}
	discussion := a.thread
	a.openSection(h.context(), section{kind: sectionAll})
	frame()
	if a.thread != nil || !p.panelOpen || p.savedDiscussion != discussion {
		t.Fatal("news discussion remained active outside the feed")
	}
	a.openSection(h.context(), section{kind: sectionNews})
	frame()
	if a.thread != discussion || p.sidePost != post {
		t.Fatal("returning to the feed lost the open discussion")
	}
	menu()
	click(a.catalog().T("nav.settings"))
	h.render(base+"-settings.png", draw)
	click(a.catalog().T("news.show_reactions"))
	click(a.catalog().T("news.follow_comments"))
	click(a.catalog().T("audio.close"))
	frame()
	if !p.follow || !p.showReactionsUnder {
		t.Fatal("feed settings did not persist")
	}
	h.render(base+"-reaction-chips.png", draw)
	for i, candidate := range v.posts {
		v.list.ScrollTo(i)
		frame()
		if p.sidePost != candidate {
			t.Fatalf("comments skipped post %d", i)
		}
		if (candidate.discussion() != nil) != (a.thread != nil) {
			t.Fatalf("wrong discussion availability for post %d", i)
		}
	}
	v.list.ScrollTo(0)
	frame()
	click(a.catalog().T("audio.close"))
	frame()
	if p.panelOpen || a.thread != nil {
		t.Fatal("header did not close the panel")
	}
	post.comments.click.Click()
	frame()
	post.comments.click.Click()
	frame()
	if p.panelOpen || a.thread != nil {
		t.Fatal("repeat click did not close the panel")
	}
	post.comments.click.Click()
	frame()
	h.size = image.Pt(520, 760)
	frame()
	if a.section.kind == sectionNews || a.thread == nil || a.thread.news || a.thread.from != post.channel.ID {
		t.Fatal("narrow window did not preserve the open discussion")
	}
	h.render(base+"-comments-narrow.png", draw)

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

func TestNewsViewerUsesFeedOrderAcrossChannels(t *testing.T) {
	h := newViewerHarness(t)
	first, second, third := h.store.photos[4], h.store.photos[2], h.store.photos[0]
	second.Key.ChatID = 2
	second.Key.MessageID = first.Key.MessageID
	var p newsPage
	p.results.posts = []*newsPost{{messages: []model.Message{first}}, {messages: []model.Message{second, third}}}
	p.searching = true
	v := h.viewer
	p.openMedia(v, first, -1)
	h.frame()
	items, _, exhausted, _, _ := v.snapshot()
	if len(items) != 3 || exhausted != [2]bool{true, true} || items[0].Key != first.Key || items[1].Key != second.Key || items[2].Key != third.Key {
		t.Fatal("viewer lost the result order or paged the channel")
	}
	v.next.Click()
	h.frame()
	if v.chat != second.Key.ChatID || items[v.currentIndex(items)].Key != second.Key {
		t.Fatal("could not advance to the same message ID in another channel")
	}
	v.thumbState[first.Key].click.Click()
	h.frame()
	if v.chat != first.Key.ChatID || items[v.currentIndex(items)].Key != first.Key {
		t.Fatal("thumbnail selected the wrong channel")
	}
}

func TestNewsReplyIgnoresOtherChannelHistory(t *testing.T) {
	p := chatPage{chat: 1, source: &lookupStore{}, messages: []model.Message{{Key: model.MessageKey{ChatID: 1, MessageID: 7}, Text: "Other channel"}}}
	got, state, _ := p.referenced(2, 7)
	if state != model.LookupFound || got.Key.ChatID != 2 || got.Key.MessageID != 7 {
		t.Fatalf("reply resolved to %v", got.Key)
	}
}

type pagedNewsStore struct {
	*galleryStore
	model.NewsSource
	batches []model.NewsBatch
	offsets chan model.NewsPosition
}

func (s *pagedNewsStore) News(_ context.Context, tab model.NewsTab, offset model.NewsPosition) (model.NewsBatch, error) {
	s.offsets <- offset
	return s.batches[int(offset.ID)-1], nil
}
func TestNewsViewerLoadsPastTextOnlyPage(t *testing.T) {
	store := &pagedNewsStore{galleryStore: newGalleryStore(), offsets: make(chan model.NewsPosition, 4)}
	first, last := store.photos[1], store.photos[2]
	channels := map[int64]model.Chat{1: {ID: 1, Kind: model.KindChannel}}
	store.batches = []model.NewsBatch{
		{Channels: channels, Messages: []model.Message{{Key: model.MessageKey{ChatID: 1, MessageID: 21}, Text: "Between photos"}}, More: true, Next: model.NewsPosition{ID: 2}},
		{Channels: channels, Messages: []model.Message{last}},
	}
	var p newsPage
	p.tab = model.NewsAdded
	list := p.currentList()
	list.appendBatch(model.NewsBatch{Channels: channels, Messages: []model.Message{first}, More: true, Next: model.NewsPosition{ID: 1}}, p.tab)
	list.loaded = true
	v := newMediaViewer(store, &imageOps{}, func() {})
	defer v.Destroy()
	p.openMedia(v, first, -1)
	waitFor(t, "next feed photo", func() { v.news.update(v) }, func() bool { return len(v.items) == 2 })
	if a, b := <-store.offsets, <-store.offsets; a.ID != 1 || b.ID != 2 || list.more {
		t.Fatal("unexpected pagination cursor")
	}
	v.show(v.items, 1, true)
	if v.current != last.Key.MessageID || list.list.Position.First != 2 {
		t.Fatal("viewer did not reveal the loaded post in the feed")
	}
}
