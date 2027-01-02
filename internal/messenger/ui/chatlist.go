// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"sort"
	"strings"
	"time"

	"komarugram/internal/diagnostics"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/wdk/keynav"
	"gio-mw/widget/scroll"

	"gioui.org/io/key"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

const (
	chatRowHeight  = unit.Dp(64)
	chatAvatarSize = unit.Dp(48)
	listTopGap     = unit.Dp(6)
	searchHeader   = chatHeaderSize
	chatRowPadding = unit.Dp(10)
	chatRowMargin  = unit.Dp(6)
	// chatAvatarInset is where avatars start in wide and narrow lists alike,
	// so that they stay in place when the list collapses.
	chatAvatarInset = chatRowMargin + chatRowPadding
)

// chatList is the list of chats of a section.
type chatList struct {
	secrets *secretPage
	tags    *folderTagSettings
	tagRows []chatFolderTag
	// The store replaces snapshots on change. Reuse the ordered folder view
	// through hover and animation frames that read the same snapshots.
	folder                    *model.Folder
	folderInput, folderRows   []model.Chat
	archiveInput, archiveRows []model.Chat
	archiveEnabled            func() bool
	archiveSwitch             chatSwitchRow
	archiveSwitchShown        bool
	leadingRows               int
	// toast is what to tell of what happened in the list: the list, too
	// narrow for a long error, does not draw it, but the App, in the chat
	// open or over the window (relayListToast).
	toast  toast
	avatar avatarLayout
	// badges draw the marks around a chat's name: see App.badges.
	badges badgesLayout
	// presence tells when the users of private chats were online, for the
	// dot on their avatars; nil for none.
	presence model.PresenceSource
	list     scroll.List
	rows     map[int64]*chatRow
	// shown are the chats laid out in the last frame; only they can have
	// been clicked.
	shown  []int64
	search *searchBar
	// keys move the cursor over what the search found, while its field has
	// the keyboard.
	keys keynav.Keys
	// panel searches messages too, when the store can; nil filters the
	// chats by title only.
	panel *searchPanel
	// items are the search results laid out in the last frame.
	items []searchItem
	// menu is the menu of a chat right-clicked. It is drawn over the window
	// (layoutMenu): a list narrowed to its avatars has no room for it.
	// menuShown tells whether the rows it is of were laid out in this
	// frame, menuTop where they start in the list.
	menu      chatRowMenu
	menuShown bool
	menuTop   int
	selection chatSelection
	// queue tells of what goes to Telegram one after another.
	queue queuePanel
	// reorder drags the pinned chats into another order.
	reorder pinReorder
	// overlays says how the menus are drawn; nil draws them opaque. bd is
	// the recording of the rows behind them in the frame drawn last, nil
	// when nothing blurs it.
	overlays func() overlayPrefs
	bd       *blurBackdrop
	// previews draw the thumbnails and custom emoji of the last messages;
	// nil draws neither. animate tells whether the emoji may play.
	previews *previewMedia
	animate  func() bool
	// activity tells what others do in the chats, drawn in place of their
	// last messages; nil for nothing.
	activity model.ActivitySource
	// stories are those with stories now, drawn first in all chats and the
	// archive, nil for none; openStories opens a peer's. storiesShown tells
	// whether the last frame had the row.
	stories      model.StorySource
	storiesRow   storiesRow
	openStories  func(model.StoryPeer)
	storiesShown bool
	// storiesHeight is how tall the row of stories was last laid out.
	storiesHeight int
	// invalidate draws the list again, as its row of stories scrolls.
	invalidate func()
	// communityBadges are the marks on the avatars of chats of communities
	// shown apart, which open them.
	communityBadges map[int64]*communityBadge
}

// overlayPrefs is how the list's overlays are drawn.
func (l *chatList) overlayPrefs() overlayPrefs {
	if l.overlays == nil {
		return overlayPrefs{opacity: float32(composerBlurOpacity)}
	}
	return l.overlays()
}

// menuBackdrop is what the list's menus blur, nil for opaque ones.
func (l *chatList) menuBackdrop() *blurBackdrop {
	if l.overlayPrefs().menus {
		return l.bd
	}
	return nil
}

// chatPick is a chat picked in the list: a chat of the list or found by a
// search, or a message found in one.
type chatPick struct {
	ID int64
	// Chat is the chat picked from search results, which may not be in the
	// account's chat list.
	Chat *model.Chat
	// Message is the message to open the chat at, 0 for none.
	Message model.MessageID
	// Transcript opens a search hit with its speech text expanded.
	Transcript bool
	// End opens the chat at its newest message, ignoring its saved position.
	End bool
	// Community is set for the community ID of a chat, picked by its badge.
	Community bool
}

type chatRow struct {
	surface
	line  previewLine
	check wdk.FloatTween
}

func newChatList() *chatList {
	return &chatList{
		list:   scroll.List{List: layout.List{Axis: layout.Vertical}, OneStop: true},
		rows:   make(map[int64]*chatRow),
		search: newSearchBar(),
	}
}

func (l *chatList) row(id int64) *chatRow {
	r, ok := l.rows[id]
	if !ok {
		r = new(chatRow)
		l.rows[id] = r
	}
	return r
}

// visible returns the chats the section lists.
func (l *chatList) visible(sec section, folders []model.Folder, chats []model.Chat, catalog localization.Catalog) []model.Chat {
	if sec.kind == sectionArchive {
		chats = l.archived(chats)
	} else {
		l.archiveInput, l.archiveRows = nil, nil
	}
	if sec.kind == sectionFolder || sec.kind == sectionArchive && sec.folder != 0 {
		for i := range folders {
			f := &folders[i]
			if f.ID != sec.folder {
				continue
			}
			if l.folder != f || !sameChatSnapshot(l.folderInput, chats) {
				rules := *f
				if sec.kind == sectionArchive {
					rules = rules.ForArchive()
				}
				l.folder, l.folderInput, l.folderRows = f, chats, rules.Chats(chats)
			}
			return l.folderRows
		}
		return nil
	}
	l.folder, l.folderInput, l.folderRows = nil, nil, nil
	var match func(model.Chat) bool
	if sec.kind == sectionSearch {
		query := strings.ToLower(strings.TrimSpace(l.search.Text()))
		if query != "" {
			match = func(c model.Chat) bool { return strings.Contains(strings.ToLower(catalog.ChatTitle(c)), query) }
		}
	}
	if match == nil {
		return chats
	}
	var out []model.Chat
	for _, c := range chats {
		if match(c) {
			out = append(out, c)
		}
	}
	return out
}

func sameChatSnapshot(a, b []model.Chat) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

func (l *chatList) archived(chats []model.Chat) []model.Chat {
	if sameChatSnapshot(l.archiveInput, chats) {
		return l.archiveRows
	}
	var archived []model.Chat
	for _, c := range chats {
		if c.Archived {
			c.Pinned, c.PinRank = false, 0
			archived = append(archived, c)
		}
	}
	model.SortChats(archived)
	l.archiveInput, l.archiveRows = chats, archived
	return archived
}

// searching reports whether the search panel shows its results.
func (l *chatList) searching(sec section, narrow bool) bool {
	return l.panel != nil && sec.kind == sectionSearch && !narrow
}

// Update returns what the user picked, if anything.
func (l *chatList) Update(gtx layout.Context, sec section, catalog localization.Catalog) (chatPick, bool) {
	s := &l.selection
	if s.section != sec {
		s.reset()
	}
	if s.active() && s.update(gtx, l, catalog) || l.queue.update(gtx, catalog) {
		return chatPick{}, false
	}
	l.search.hint = catalog.T("chat.search")
	if l.keys.Entered(l.search.Update(gtx)) && strings.TrimSpace(l.search.Text()) != "" {
		// Enter with no row chosen opens the first, as in Telegram Desktop.
		l.keys.EnterFirst()
	}
	if l.panel != nil && sec.kind == sectionSearch {
		l.panel.Update(gtx, l.search.Text())
		// A chat picked from what was found goes first in the search
		// history, as does one picked from the history itself.
		typed := strings.TrimSpace(l.search.Text()) != ""
		remember := func(c model.Chat) {
			if store := l.panel.recent.store; store != nil {
				store.BumpRecentChat(c)
			}
		}
		for _, it := range l.items {
			switch {
			case it.chat != nil && clickedAway(gtx, &l.row(it.chat.ID).click):
				c := *it.chat
				if typed || it.recent {
					remember(c)
				}
				return chatPick{ID: c.ID, Chat: &c}, true
			case it.found != nil && clickedAway(gtx, &l.panel.foundRow(it.found.Message.Key).click):
				c := it.found.Chat
				if typed {
					remember(c)
				}
				return chatPick{ID: c.ID, Chat: &c, Message: it.found.Message.Key.MessageID, Transcript: it.found.Message.Transcript != nil}, true
			}
		}
	}
	for _, id := range l.shown {
		if b := l.communityBadges[id]; !s.active() && b != nil && b.community != 0 && clickedAway(gtx, &b.click) {
			return chatPick{ID: b.community, Community: true}, true
		}
		row := l.row(id)
		if click, ok := row.click.Update(gtx); ok {
			clickedAway(gtx, &row.click)
			if sec.kind != sectionSearch && (s.active() || click.Modifiers&(key.ModShortcut|key.ModShift) != 0) {
				s.toggle(id, click.Modifiers&key.ModShift != 0)
				return chatPick{}, false
			}
			l.clearUnreadMark(id)
			return chatPick{ID: id}, true
		}
	}
	if p, ok := l.storiesRow.clicked(gtx); ok && l.openStories != nil {
		l.openStories(p)
	}
	return chatPick{}, false
}

// holdsKeyboard reports whether the keyboard is with a row of the list or
// with its search.
func (l *chatList) holdsKeyboard(gtx layout.Context) bool {
	if gtx.Focused(&l.search.field) {
		return true
	}
	for _, id := range l.shown {
		if gtx.Focused(&l.row(id).click) {
			return true
		}
	}
	for _, it := range l.items {
		if it.chat != nil && gtx.Focused(&l.row(it.chat.ID).click) || it.found != nil && gtx.Focused(&l.panel.foundRow(it.found.Message.Key).click) {
			return true
		}
	}
	return false
}

// storyPeers are the peers of the stories row shared by all chats and the
// archive. The collapsed avatar column has no stories row.
func (l *chatList) storyPeers(sec section, narrow bool) []model.StoryPeer {
	if l.stories == nil || narrow || sec.kind != sectionAll && sec.kind != sectionArchive {
		return nil
	}
	return l.stories.StoryPeers()
}

// Layout draws the list in the exact size of the constraints.
func (l *chatList) Layout(gtx layout.Context, sec section, folders []model.Folder, chats []model.Chat, selected int64, narrow bool, catalog localization.Catalog) layout.Dimensions {
	end := diagnostics.From(gtx.Values).Begin("chat-list")
	defer end()
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	fillWindowSurface(gtx, sc.Surface.Color, size)
	l.menuShown = false
	l.archiveSwitchShown = false
	clear(l.tagRows)
	l.tagRows = l.tagRows[:0]

	// Only search has a header; otherwise the chats take the full height
	// under a small gap.
	headerHeight := gtx.Dp(listTopGap)
	if sec.kind == sectionSearch && !narrow {
		headerHeight = gtx.Dp(searchHeader)
		offset(gtx, image.Pt(gtx.Dp(12), (headerHeight-gtx.Dp(searchFieldHeight))/2), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(size.X-gtx.Dp(24), headerHeight))
			return l.search.Layout(gtx, catalog)
		})
	}

	if l.searching(sec, narrow) {
		panelTop := headerHeight
		headerHeight += l.panel.headerHeight(gtx)
		offset(gtx, image.Pt(0, panelTop), func(gtx layout.Context) layout.Dimensions {
			l.panel.layoutHeader(gtx, catalog)
			return layout.Dimensions{}
		})
		// The results of the other tab slide in, as a tab's content does.
		area := image.Rect(0, headerHeight, size.X, max(size.Y, headerHeight))
		l.panel.tabs.Slide(gtx, area, func(gtx layout.Context) layout.Dimensions {
			return l.keys.Field(gtx, &l.search.field, func(gtx layout.Context) layout.Dimensions {
				return l.layoutResults(gtx, selected, catalog)
			})
		})
		if text := l.panel.failure(catalog); text != "" {
			l.toast.Show(text)
		}
		return layout.Dimensions{Size: size}
	}
	l.items = l.items[:0]

	if !narrow {
		l.tagRows = l.tags.visible(l.tagRows, folders, sec.folder)
	}
	allDialogs := chats
	if sec.kind != sectionFolder && sec.kind != sectionArchive {
		chats = model.MainDialogs(chats)
	}
	l.menu.all = chats
	if sec.kind == sectionAll || sec.kind == sectionSaved {
		chats = communityRows(chats, catalog)
	}
	if l.selection.active() {
		l.reorder.pressed = 0
	}
	chats = l.reorder.update(gtx, sec, chats, l.shown, &l.toast, catalog)
	if id := l.reorder.menu; id != 0 {
		l.reorder.menu = 0
		l.menu.show(gtx, sec, chats, id)
	}
	if l.reorder.dragging {
		l.menu.open = false
	}
	visible := l.visible(sec, folders, chats, catalog)
	l.selection.sync(sec, visible)
	l.queue.sync(&l.toast, catalog)
	bottom := max(l.selection.height(gtx), l.queue.height(gtx, l.selection.active()))
	listGtx := gtx
	listGtx.Constraints = layout.Exact(image.Pt(size.X, max(size.Y-headerHeight, 0)))
	// The rows are recorded to be drawn again, blurred, behind whatever
	// overlay blurs them.
	overlays := l.overlayPrefs()
	recording := overlays.menus
	l.bd = nil
	rows := func(gtx layout.Context) layout.Dimensions {
		now := time.Now()
		l.shown, l.menu.secretShown = l.shown[:0], l.menu.secretShown[:0]
		// Stories keep their place above either list. Keep chat rows anchored
		// when one of the leading rows comes or goes while scrolled.
		peers := l.storyPeers(sec, narrow)
		l.storiesShown = len(peers) > 0
		if !l.storiesShown {
			l.storiesRow.shown = l.storiesRow.shown[:0]
		}
		var prefix [3]layout.Widget
		leading := prefix[:0]
		if l.storiesShown {
			leading = append(leading, func(gtx layout.Context) layout.Dimensions {
				invalidate := l.invalidate
				if invalidate == nil {
					invalidate = func() {}
				}
				dims := l.storiesRow.layout(gtx, peers, l.avatar, catalog, invalidate)
				l.storiesHeight = dims.Size.Y
				return dims
			})
		}
		canSwitch := l.showsArchiveSwitch(sec)
		if canSwitch && (sec.kind == sectionArchive || l.archiveSwitch.preview(allDialogs, true, catalog) != "") {
			l.archiveSwitchShown = true
			leading = append(leading, func(gtx layout.Context) layout.Dimensions {
				return l.archiveSwitch.layout(gtx, allDialogs, sec.kind == sectionAll, narrow, catalog)
			})
		} else if !canSwitch {
			l.archiveSwitch.snapshot, l.archiveSwitch.summary = nil, ""
		}
		// Merge only the displayed positions. Cloud menus, pins and filters
		// keep their original snapshot, even for a very long list.
		var private []*secretDialog
		if sec.kind == sectionAll && l.secrets != nil {
			private = l.secrets.dialogs
			for i, d := range private {
				d.slot = i + sort.Search(len(visible), func(j int) bool {
					return !visible[j].Pinned && (d.Pinned || visible[j].SortTime().Before(d.LastTime))
				})
			}
		}
		first := len(leading)
		if first != l.leadingRows && (l.list.Position.First > 0 || l.list.Position.Offset > 0) {
			l.list.Position.First = max(l.list.Position.First+first-l.leadingRows, 0)
		}
		l.leadingRows = first
		if len(visible) == 0 && len(private) == 0 && (!l.storiesShown || sec.kind == sectionArchive) {
			message := "chat.not_found"
			if sec.kind == sectionArchive {
				message = "chat_archive.empty"
				if sec.folder != 0 {
					message = "chat_archive.empty_folder"
				}
			}
			empty := func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(24)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, catalog.T(message), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 2)
				})
			}
			if first == 0 {
				return layout.N.Layout(gtx, empty)
			}
			leading = append(leading, empty)
			first++
		}
		// Scroll the last chat clear of the floating selection bar without
		// moving the rows when selection starts.
		end := len(visible) + len(private) + first
		n := end
		if bottom > 0 {
			n++
		}
		dims := l.list.Layout(gtx, n, func(gtx layout.Context, i int) layout.Dimensions {
			if i == end {
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, bottom)}
			}
			if i < len(leading) {
				return leading[i](gtx)
			}
			i -= first
			if len(private) > 0 {
				before := sort.Search(len(private), func(j int) bool { return private[j].slot >= i })
				if before < len(private) && private[before].slot == i {
					d := private[before]
					dims := l.secrets.layoutRow(gtx, catalog, narrow, l, d)
					if d.ID != 0 && l.menu.secret != nil {
						l.menu.secretShown = append(l.menu.secretShown, d.ID)
						l.menu.rowOp(gtx, d.ID, dims.Size)
					}
					return dims
				}
				i -= before
			}
			c := visible[i]
			if sec.kind == sectionAll && c.Pinned && c.ID == l.reorder.lifted {
				// The lifted row is drawn over the others, after them.
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(chatRowHeight))}
			}
			l.shown = append(l.shown, c.ID)
			if slide := l.reorder.offset(c.ID, gtx.Now); slide != 0 {
				defer op.Offset(image.Pt(0, int(math.Round(float64(slide))))).Push(gtx.Ops).Pop()
			}
			dims := l.layoutRow(gtx, c, c.ID == selected, narrow, now, catalog)
			l.menu.rowOp(gtx, c.ID, dims.Size)
			if c.Pinned && sec.kind == sectionAll && !l.selection.active() {
				l.reorder.rowOp(gtx, c.ID, dims.Size)
			}
			return dims
		})
		l.reorder.drawn = 0
		if i := chatIndex(visible, l.reorder.lifted); sec.kind == sectionAll && l.reorder.lifted != 0 && i >= 0 {
			c := visible[i]
			l.reorder.layoutLifted(gtx, l.slotTop(gtx, i+first), func(gtx layout.Context) layout.Dimensions {
				return l.layoutRow(gtx, c, c.ID == selected, narrow, now, catalog)
			})
		}
		l.reorder.animate(gtx)
		return dims
	}
	offset(listGtx, image.Pt(0, headerHeight), func(gtx layout.Context) layout.Dimensions {
		if sec.kind == sectionSearch && !narrow {
			all := rows
			rows = func(gtx layout.Context) layout.Dimensions { return l.keys.Field(gtx, &l.search.field, all) }
		}
		if !recording {
			return rows(gtx)
		}
		record := op.Record(gtx.Ops)
		dims := rows(gtx)
		call := record.Stop()
		call.Add(gtx.Ops)
		l.bd = newBackdrop(call, overlays.opacity)
		return dims
	})
	// Over the rows, which would keep the press from anything under them.
	menuGtx := listGtx
	offset(menuGtx, image.Pt(0, headerHeight), func(gtx layout.Context) layout.Dimensions {
		l.reorder.areaOp(gtx)
		l.menu.areaOp(gtx)
		return layout.Dimensions{}
	})
	// Register presses for the rows of this frame, including the first frame after a folder switch.
	l.menu.update(gtx, sec, visible, l.shown, &l.toast, catalog)
	l.menuShown, l.menuTop = true, headerHeight
	l.queue.layout(gtx, wdk.AnimationsEnabled(gtx), catalog)
	l.selection.layout(gtx, l, catalog)
	return layout.Dimensions{Size: size}
}

// layoutMenu draws the menu of a chat over the whole of gtx, the window,
// in which the list is at origin; bd is what it blurs there, nil for an
// opaque menu. It goes after what the window draws beside the list.
func (l *chatList) layoutMenu(gtx layout.Context, origin image.Point, bd *blurBackdrop, catalog localization.Catalog) {
	if !l.menuShown {
		return
	}
	l.menu.layout(gtx, origin.Add(image.Pt(0, l.menuTop)), bd, catalog)
	l.menu.folderChoice.layout(gtx, catalog)
	l.selection.layoutMenu(gtx, origin)
	l.queue.layoutMenu(gtx, origin)
}

// chatIndex is where the chat of id is in chats, -1 for nowhere.
func chatIndex(chats []model.Chat, id int64) int {
	for i, c := range chats {
		if c.ID == id {
			return i
		}
	}
	return -1
}

// slotTop is where the list's element k is, by the position the list was
// laid out at. The stories row is the only variable-height row in All chats.
func (l *chatList) slotTop(gtx layout.Context, k int) int {
	height := func(j int) int {
		if j == 0 && l.storiesShown {
			return l.storiesHeight
		}
		return gtx.Dp(chatRowHeight)
	}
	pos := l.list.Position
	y := -pos.Offset
	for j := pos.First; j < k; j++ {
		y += height(j)
	}
	for j := k; j < pos.First; j++ {
		y -= height(j)
	}
	return y
}

// withMembersLine gives c, a chat found by a search or remembered from one,
// how big it is as its line, when it has no message to show.
func withMembersLine(c model.Chat, catalog localization.Catalog) model.Chat {
	if c.Last.IsZero() && c.Members > 0 {
		key := "status.members"
		if c.Kind == model.KindChannel {
			key = "status.subscribers"
		}
		c.Last.Text = catalog.Count(key, c.Members, nil)
	}
	return c
}

// layoutResults draws the results of the search panel.
func (l *chatList) layoutResults(gtx layout.Context, selected int64, catalog localization.Catalog) layout.Dimensions {
	l.items = l.panel.items(catalog)
	var private []*secretDialog
	if l.secrets != nil && l.panel.section == model.SearchChats {
		private = l.secrets.matching(l.search.Text())
		if len(private) > 0 && len(l.items) == 1 && l.items[0].status && !l.panel.results.Loading && l.panel.results.Err == nil {
			l.items = nil
		}
	}
	l.shown = l.shown[:0]
	now := time.Now()
	recent := &l.panel.recent
	overlays := l.overlayPrefs()
	l.bd = nil
	var record op.MacroOp
	if overlays.menus {
		record = op.Record(gtx.Ops)
	}
	dims := l.list.Layout(gtx, len(private)+len(l.items), func(gtx layout.Context, i int) layout.Dimensions {
		if i < len(private) {
			return l.secrets.layoutRow(gtx, catalog, false, l, private[i])
		}
		it := l.items[i-len(private)]
		switch {
		case it.recentHeading:
			return recent.layoutHeading(gtx, catalog)
		case it.chat != nil:
			// Search rows have no community shortcut: the whole row opens
			// the result, including the corner of its avatar.
			row := l.row(it.chat.ID)
			dims := l.layoutRowWith(gtx, &row.surface, &row.line, withMembersLine(*it.chat, catalog), it.chat.ID == selected, false, now, catalog)
			if it.recent {
				recent.rowOp(gtx, it.chat.ID, dims.Size)
			}
			return dims
		case it.found != nil:
			return l.layoutFound(gtx, l.panel, *it.found, false, now, catalog)
		case it.heading != "":
			return layoutHeading(gtx, it.heading)
		}
		return l.panel.layoutStatus(gtx, catalog)
	})
	l.panel.moreNear(l.list.Position, len(l.items)+len(private))
	if overlays.menus {
		call := record.Stop()
		call.Add(gtx.Ops)
		l.bd = newBackdrop(call, overlays.opacity)
	}
	// Over the rows, which would keep the press from anything under them.
	recent.areaOp(gtx)
	recent.layoutMenu(gtx, l.menuBackdrop(), catalog)
	return dims
}

func (l *chatList) layoutRow(gtx layout.Context, c model.Chat, selected, narrow bool, now time.Time, catalog localization.Catalog) layout.Dimensions {
	row := l.row(c.ID)
	progress := avatarSelection(gtx, &row.check, l.selection.ids[c.ID])
	dims := l.drawRow(gtx, &row.surface, &row.line, c, selected, narrow, now, catalog, progress)
	if c.Community != 0 && c.Kind != model.KindCommunity && !l.selection.active() && progress == 0 {
		// Over the row, which would take its click.
		sc := scheme(gtx)
		ring := sc.Surface.Color
		if selected {
			ring = sc.SecondaryContainer.Color
		}
		px := gtx.Dp(chatAvatarSize)
		l.layoutCommunityBadge(gtx, c, image.Pt(gtx.Dp(chatAvatarInset), (dims.Size.Y-px)/2), px, ring, catalog)
	} else if b := l.communityBadges[c.ID]; b != nil {
		b.community = 0
	}
	return dims
}

// layoutRowWith draws the row of c, which takes its clicks with r, its
// last message with line; nil draws it as plain text.
func (l *chatList) layoutRowWith(gtx layout.Context, r *surface, line *previewLine, c model.Chat, selected, narrow bool, now time.Time, catalog localization.Catalog) layout.Dimensions {
	return l.drawRow(gtx, r, line, c, selected, narrow, now, catalog, 0)
}

func (l *chatList) drawRow(gtx layout.Context, r *surface, line *previewLine, c model.Chat, selected, narrow bool, now time.Time, catalog localization.Catalog, progress float32) layout.Dimensions {
	sc := scheme(gtx)
	margin := gtx.Dp(chatRowMargin)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(chatRowHeight))

	titleColor := sc.Surface.OnColor
	textColor := sc.SurfaceVariant.OnColor
	accent := sc.Primary.Color
	// Rows span the list edge to edge, square, as the news index's do; the
	// open chat is marked with a quiet fill, its text in the usual colors.
	background := sc.SecondaryContainer.Color.SetOpacity(0)
	if selected {
		background = sc.SecondaryContainer.Color
	}
	style := surfaceStyle{
		background: background,
		content:    titleColor,
		button:     catalog.ChatTitle(c),
		checkable:  true,
		selected:   selected,
		current:    selected,
	}
	if l.selection.active() && selectableChat(c) {
		style.role, style.selected = semantic.CheckBox, l.selection.ids[c.ID]
		if style.selected {
			titleColor = accent
		}
	}
	if c.Kind == model.KindSecret && c.SecretPeer != 0 {
		// The same peer can also have a story and an ordinary dialog.
		style.button = catalog.T("secret_chat.title") + ", " + style.button
	}
	return r.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		pad := gtx.Dp(chatRowPadding)
		avatarPx := gtx.Dp(chatAvatarSize)
		avatarY := (size.Y - avatarPx) / 2
		avatarX := gtx.Dp(chatAvatarInset)
		offset(gtx, image.Pt(avatarX, avatarY), func(gtx layout.Context) layout.Dimensions {
			id, kind := c.ID, c.Kind
			if c.Kind == model.KindSecret && c.SecretPeer != 0 {
				id, kind = c.SecretPeer, model.KindUser
			}
			ring := sc.Surface.Color
			if selected {
				ring = sc.SecondaryContainer.Color
			}
			return selectableAvatar(gtx, id, kind, catalog.ChatTitle(c), l.avatar, chatAvatarSize, progress, false, ring)
		})
		if narrow && c.Kind == model.KindSecret {
			px := gtx.Dp(18)
			offset(gtx, image.Pt(avatarX, avatarY), func(gtx layout.Context) layout.Dimensions {
				fillRounded(gtx, sc.Surface.Color, image.Pt(px, px), px/2)
				return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return iconPrivacy(gtx, secretAccent(gtx)) })
			})
		}
		if progress == 0 && chatOnline(gtx, c, l.presence) {
			ring := sc.Surface.Color
			if selected {
				ring = sc.SecondaryContainer.Color
			}
			if c.Community == 0 {
				// A chat of a community has its badge there.
				drawOnlineDot(gtx, image.Pt(avatarX, avatarY), avatarPx, ring)
			}
		}

		badgeBackground, badgeText := sc.Primary.Color, sc.Primary.OnColor
		if c.Muted {
			badgeBackground, badgeText = sc.Outline, sc.Surface.Color
		}
		if narrow && progress > 0 {
			return layout.Dimensions{Size: size}
		}
		if narrow {
			right := image.Pt(avatarX+avatarPx+gtx.Dp(4), avatarY+avatarPx-gtx.Dp(16))
			marks := rowMarks{unread: c.Unread, reminder: l.reminder(c), background: badgeBackground, foreground: badgeText, gap: gtx.Dp(2)}
			if marks.mark, marks.marked = shownMark(gtx, c.Marks); marks.marked {
				marks.markMuted = chatMarkMuted(c, marks.mark)
			}
			_, leaving := line.rowBadges().layout(gtx, right, marks)
			leaving.Add(gtx.Ops)
		} else {
			textX := avatarX + avatarPx + pad
			textWidth := size.X - margin - pad - textX
			drafted := sc.Error.Color
			top := gtx.Dp(11)
			if len(l.tagRows) > 0 && c.Kind != model.KindSecret {
				stack := op.Offset(image.Pt(textX, size.Y-gtx.Dp(20))).Push(gtx.Ops)
				tagged := layoutFolderTags(gtx, l.tagRows, c, textWidth)
				stack.Pop()
				if tagged {
					top = gtx.Dp(2)
				}
			}
			l.layoutRowText(gtx, c, line, image.Rect(textX, top, textX+textWidth, size.Y-gtx.Dp(11)),
				titleColor, textColor, accent, drafted, badgeBackground, badgeText, now, catalog)
		}
		return layout.Dimensions{Size: size}
	})
}

// layoutRowText draws the title, time, last message and unread counter in
// area.
func (l *chatList) layoutRowText(gtx layout.Context, c model.Chat, line *previewLine, area image.Rectangle, titleColor, textColor, accent, drafted, badgeBackground, badgeText token.MatColor, now time.Time, catalog localization.Catalog) {
	measure := func(w layout.Widget) (layout.Dimensions, op.CallOp) {
		macro := op.Record(gtx.Ops)
		dims := w(gtx)
		return dims, macro.Stop()
	}
	width := area.Dx()
	gtx.Constraints = layout.Constraints{Max: image.Pt(width, area.Dy())}

	// Top line: title, and the time with the mark of whether the last
	// message, the account's, was read.
	timeDims, timeCall := measure(func(gtx layout.Context) layout.Dimensions {
		if c.LastTime.IsZero() {
			return layout.Dimensions{} // A chat found by a search.
		}
		state := c.LastSendState()
		if line != nil && shownDraft(c) != nil && state != model.SendFailed {
			// The mark is of the message whose place the draft takes.
			state = model.SendNone
		}
		return markedTime(gtx, state, chatTime(c.LastTime, now, catalog), textColor, accent)
	})
	titleGtx := gtx
	titleGtx.Constraints.Max.X = max(width-timeDims.Size.X-gtx.Dp(8), 0)
	offset(titleGtx, area.Min, func(gtx layout.Context) layout.Dimensions {
		var before, after layout.Widget
		if l.badges != nil {
			before, after = l.badges(c.Badges, catalog.ChatTitle(c), 16, false)
		}
		return withBadges(gtx, before, func(gtx layout.Context) layout.Dimensions {
			kind := chatKindIcon(c.Kind)
			if kind == nil {
				return label(gtx, catalog.ChatTitle(c), token.TypestyleTitleSmallEmphasized, titleColor, 1)
			}
			// As materialgram marks them: groups, channels and bots have
			// an icon of their kind before the title.
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return exact(gtx, image.Pt(gtx.Dp(16), gtx.Dp(16)), func(gtx layout.Context) layout.Dimensions {
						col := titleColor
						if c.Kind == model.KindSecret {
							col = secretAccent(gtx)
						}
						return kind(gtx, col)
					})
				}),
				layout.Rigid(layout.Spacer{Width: 4}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, catalog.ChatTitle(c), token.TypestyleTitleSmallEmphasized, titleColor, 1)
				}),
			)
		}, after)
	})
	offset(gtx, image.Pt(area.Max.X-timeDims.Size.X, area.Min.Y+gtx.Dp(2)), func(gtx layout.Context) layout.Dimensions {
		timeCall.Add(gtx.Ops)
		return timeDims
	})

	// Bottom line: sender, message, the unread counter and the mark of an
	// unread mention or reaction.
	lineY := area.Min.Y + gtx.Dp(22)
	messageWidth := width
	// A pinned chat with nothing unread shows the pin where the counter would
	// be, as Telegram Desktop's list does.
	marks := rowMarks{unread: c.Unread, reminder: l.reminder(c), background: badgeBackground, foreground: badgeText, pinned: c.Pinned, pin: textColor, gap: gtx.Dp(4)}
	if marks.mark, marks.marked = shownMark(gtx, c.Marks); marks.marked {
		marks.markMuted = chatMarkMuted(c, marks.mark)
	}
	taken, leaving := line.rowBadges().layout(gtx, image.Pt(area.Max.X, lineY+gtx.Dp(1)), marks)
	defer leaving.Add(gtx.Ops)
	if taken > 0 {
		messageWidth -= taken + gtx.Dp(8)
	}
	x := area.Min.X
	if line != nil {
		lineGtx := gtx
		lineGtx.Constraints.Max.X = max(messageWidth, 0)
		offset(lineGtx, image.Pt(x, lineY), func(gtx layout.Context) layout.Dimensions {
			return l.layoutLine(gtx, line, c, textColor, accent, drafted, catalog)
		})
		return
	}
	sender, message := catalog.Preview(c.Last, catalog.ChatTitle(c), c.Kind == model.KindChannel)
	if sender != "" {
		senderGtx := gtx
		senderGtx.Constraints.Max.X = max(messageWidth/2, 0)
		dims := offset(senderGtx, image.Pt(x, lineY), func(gtx layout.Context) layout.Dimensions {
			return label(gtx, sender+": ", token.TypestyleBodyMedium, accent, 1)
		})
		x += dims.Size.X
		messageWidth -= dims.Size.X
	}
	messageGtx := gtx
	messageGtx.Constraints.Max.X = max(messageWidth, 0)
	offset(messageGtx, image.Pt(x, lineY), func(gtx layout.Context) layout.Dimensions {
		return label(gtx, message, token.TypestyleBodyMedium, textColor, 1)
	})
}

// layoutLine draws line, the last message of c or its draft, in the width
// of the constraints; what someone does in the chat now takes its place.
func (l *chatList) layoutLine(gtx layout.Context, line *previewLine, c model.Chat, fg, accent, drafted token.MatColor, catalog localization.Catalog) layout.Dimensions {
	animate := l.animate != nil && l.animate()
	if l.activity != nil && !c.Forum && line.act.update(gtx, l.activity.Activities(c.ID), 0, privateChat(c), catalog) {
		return line.act.layout(gtx, token.TypestyleBodyMedium, accent, animate)
	}
	line.update(c, catalog.ChatTitle(c), catalog, previewEmojiPx(gtx))
	return line.layout(gtx, l.previews, fg, accent, drafted, animate)
}

// privateChat reports whether c is a chat with one person, where what they
// do is told without their name.
func privateChat(c model.Chat) bool {
	return c.Kind == model.KindUser || c.Kind == model.KindBot || c.Kind == model.KindSaved || c.Kind == model.KindSecret
}

// chatOnline reports whether c marks its user online, and has the
// window drawn again when that changes.
func chatOnline(gtx layout.Context, c model.Chat, presence model.PresenceSource) bool {
	if presence == nil || c.Kind != model.KindUser || calmOf(gtx)&calmOnline != 0 {
		return false
	}
	p, ok := presence.Presence(c.ID)
	if !ok || !p.Online(gtx.Now) {
		return false
	}
	gtx.Execute(op.InvalidateCmd{At: p.At})
	return true
}

// chatKindIcon is the mark of a chat's kind, nil for private chats.
func chatKindIcon(kind model.ChatKind) wdk.IconWidget {
	switch kind {
	case model.KindSecret:
		return iconPrivacy
	case model.KindGroup:
		return iconKindGroup
	case model.KindChannel:
		return iconKindChannel
	case model.KindBot:
		return iconKindBot
	case model.KindCommunity:
		return iconKindCommunity
	}
	return nil
}
